package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	executionrun "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

var journalRunID = "automation-" + strings.Repeat("e", 32)

// journalStore 在 memoryStore 上记录保存的 journal。
type journalStore struct {
	*memoryStore
	journals map[string]automation.RunJournal
	plain    int
}

func (s *journalStore) UpdateRun(ctx context.Context, run automation.Run, status string, generation uint64) error {
	s.plain++
	return s.memoryStore.UpdateRun(ctx, run, status, generation)
}
func (s *journalStore) UpdateRunWithJournal(ctx context.Context, run automation.Run, journal automation.RunJournal, status string, generation uint64) error {
	s.journals[run.ID] = journal
	return s.memoryStore.UpdateRun(ctx, run, status, generation)
}
func (s *journalStore) GetJournal(_ context.Context, _, id string) (automation.RunJournal, error) {
	journal, ok := s.journals[id]
	if !ok {
		return automation.RunJournal{}, ErrNotFound
	}
	return journal, nil
}

// journalWorker 是能导出和导入 journal 的假 Worker。
type journalWorker struct {
	recoveryWorker
	exported  automation.RunJournal
	exportErr error
	exports   int
	imported  []automation.RunJournal
	importErr error
}

func (w *journalWorker) ExportJournal(context.Context, string, string) (automation.RunJournal, error) {
	w.exports++
	return w.exported, w.exportErr
}
func (w *journalWorker) ImportJournal(_ context.Context, journal automation.RunJournal) (automation.Run, error) {
	w.imported = append(w.imported, journal)
	return automation.Run{}, w.importErr
}

// journalFor 返回与观察 run 一致的 journal。
func journalFor(run automation.Run) automation.RunJournal {
	return automation.RunJournal{Version: automation.RunJournalVersion, Run: executionrun.Run{
		Fence:       executionrun.Fence{RunID: run.ID, ExecutionGeneration: runGeneration(run), RuntimeGeneration: 1, WriterEpoch: run.WriterEpoch},
		WorkspaceID: run.WorkspaceID, Kind: "agents", PlanDigest: "plan", Status: run.Status, Sequence: run.Sequence, Projection: json.RawMessage(`{}`)}}
}

func journalFixture(observed automation.Run) (*Service, *journalStore, *journalWorker) {
	running := observed
	running.Status = "running"
	store := &journalStore{memoryStore: &memoryStore{run: running}, journals: map[string]automation.RunJournal{}}
	worker := &journalWorker{exported: journalFor(observed)}
	worker.result = observed
	return &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Journals: store, Workers: worker}, store, worker
}

// Run 进入 waiting 或终态时，核对导出 journal 并与观察一起保存；running 观察不导出。
func TestReconcileStoresJournalOnWaitingAndTerminal(t *testing.T) {
	for _, status := range []string{automation.StatusWaiting, "succeeded", "failed", "canceled"} {
		t.Run(status, func(t *testing.T) {
			observed := automation.Run{ID: journalRunID, WorkspaceID: "w", Digest: "frozen", Status: status, ExecutionGeneration: 1, WriterEpoch: 2, Sequence: 9}
			service, store, worker := journalFixture(observed)
			if err := service.reconcile(t.Context(), store.run); err != nil {
				t.Fatal(err)
			}
			if store.run.Status != status || store.journals[journalRunID].Run.Sequence != 9 || store.plain != 0 || worker.exports != 1 {
				t.Fatalf("run = %#v, journals = %#v, plain = %d", store.run, store.journals, store.plain)
			}
		})
	}
	observed := automation.Run{ID: journalRunID, WorkspaceID: "w", Digest: "frozen", Status: "running", ExecutionGeneration: 1, WriterEpoch: 2, Sequence: 9}
	service, store, worker := journalFixture(observed)
	if err := service.reconcile(t.Context(), store.run); err != nil || worker.exports != 0 || store.plain != 1 {
		t.Fatalf("running observation exported: %d, %v", worker.exports, err)
	}
}

// 导出失败、被拒绝或 journal 与观察不一致时，观察不保存，下一轮核对重试。
func TestReconcileJournalExportFailures(t *testing.T) {
	observed := automation.Run{ID: journalRunID, WorkspaceID: "w", Digest: "frozen", Status: automation.StatusWaiting, ExecutionGeneration: 1, WriterEpoch: 2, Sequence: 9}
	service, store, worker := journalFixture(observed)
	worker.exportErr = ErrUnavailable
	if err := service.reconcile(t.Context(), store.run); !errors.Is(err, ErrUnavailable) || store.run.Status != "running" {
		t.Fatalf("transient export: %#v, %v", store.run, err)
	}
	for name, change := range map[string]func(*automation.RunJournal){
		"sequence": func(j *automation.RunJournal) { j.Run.Sequence = 10 },
		"epoch":    func(j *automation.RunJournal) { j.Run.WriterEpoch = 3 },
		"status":   func(j *automation.RunJournal) { j.Run.Status = "failed" },
		"run":      func(j *automation.RunJournal) { j.Run.RunID = "automation-" + strings.Repeat("f", 32) },
		"invalid":  func(j *automation.RunJournal) { j.Version = 0 },
	} {
		service, store, worker := journalFixture(observed)
		change(&worker.exported)
		if err := service.reconcile(t.Context(), store.run); !errors.Is(err, ErrConflict) || store.run.Status != "running" {
			t.Fatalf("%s mismatch: %#v, %v", name, store.run, err)
		}
	}
	// Worker 拒绝导出时观察也不保存：Sandbox 只在 journal 保存后删除。
	service, store, worker = journalFixture(observed)
	worker.exportErr = ErrNotFound
	if err := service.reconcile(t.Context(), store.run); !errors.Is(err, ErrNotFound) || store.run.Status != "running" || len(store.journals) != 0 || store.plain != 0 {
		t.Fatalf("rejected export: %#v, %v", store.run, err)
	}
	// 没有 journal 存储时核对与升级前相同。
	service, store, worker = journalFixture(observed)
	service.Journals = nil
	if err := service.reconcile(t.Context(), store.run); err != nil || worker.exports != 0 || store.plain != 1 {
		t.Fatalf("no journal store: %d, %v", worker.exports, err)
	}
}

// RemoteWorker 用 Bearer 令牌和工作区参数调用 journal 路由。
func TestRemoteWorkerTransfersJournal(t *testing.T) {
	token := strings.Repeat("t", 32)
	journal := journalFor(automation.Run{ID: journalRunID, WorkspaceID: "w", Status: automation.StatusWaiting, WriterEpoch: 1, Sequence: 2})
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Query().Get("workspaceId") != "w" || r.URL.Path != automation.RunJournalPath(journalRunID) {
			t.Error("wrong journal request", r.URL)
		}
		methods = append(methods, r.Method)
		if r.Method == http.MethodPut {
			var body automation.RunJournal
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Run.Sequence != 2 {
				t.Error("wrong journal body")
			}
			_ = json.NewEncoder(w).Encode(automation.Run{ID: journalRunID, WorkspaceID: "w", Status: automation.StatusWaiting})
			return
		}
		_ = json.NewEncoder(w).Encode(journal)
	}))
	defer server.Close()
	worker, err := newTestRemoteWorker(map[string]WorkerEndpoint{"w": {URL: server.URL, Token: token}})
	if err != nil {
		t.Fatal(err)
	}
	exported, err := worker.ExportJournal(t.Context(), "w", journalRunID)
	if err != nil || exported.Run.Sequence != 2 {
		t.Fatalf("export = %#v, %v", exported, err)
	}
	imported, err := worker.ImportJournal(t.Context(), exported)
	if err != nil || imported.ID != journalRunID || strings.Join(methods, ",") != "GET,PUT" {
		t.Fatalf("import = %#v, %v, %v", imported, err, methods)
	}
}
