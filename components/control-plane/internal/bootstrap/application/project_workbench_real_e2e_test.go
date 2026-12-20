package application

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectDObservations struct {
	Snapshot           api.ProjectWorkbenchSnapshot  `json:"snapshot"`
	Events             int                           `json:"events"`
	RunnerEvents       bool                          `json:"runnerEvents"`
	DispatchEvents     bool                          `json:"dispatchEvents"`
	QueuedSeen         bool                          `json:"queuedSeen"`
	MaxBusy            int                           `json:"maxBusy"`
	RestartRecovered   bool                          `json:"restartRecovered"`
	Cursor             uint64                        `json:"cursor"`
	LastRead           time.Time                     `json:"-"`
	DependencySnapshot *api.ProjectWorkbenchSnapshot `json:"dependencySnapshot,omitempty"`
}

func projectWorkbenchPath(w *dispatchRunnerWire, suffix string) string {
	return "project-workbench-" + suffix + "?workspaceId=workspace&projectId=" + url.QueryEscape(w.project.ID) + "&parentConversationId=" + url.QueryEscape(w.parent.ID)
}

func observeProjectD(t *testing.T, w *dispatchRunnerWire, e *projectRealEvidence, force bool) {
	t.Helper()
	d := e.Workbench
	if d == nil || !force && time.Since(d.LastRead) < time.Second {
		return
	}
	d.LastRead = time.Now()
	var s api.ProjectWorkbenchSnapshot
	w.call(http.MethodGet, projectWorkbenchPath(w, "snapshot"), nil, 200, &s)
	if s.SchemaVersion != 1 || s.Stale || !s.Capacity.Known || s.Capacity.Limit != 1 || s.Capacity.Busy+s.Capacity.Starting > 1 {
		t.Fatalf("D capacity/snapshot invalid: stale=%v capacity=%+v", s.Stale, s.Capacity)
	}
	if s.Capacity.Busy > d.MaxBusy {
		d.MaxBusy = s.Capacity.Busy
	}
	for _, item := range s.WorkItems {
		if item.Phase == "pending_capacity" {
			d.QueuedSeen = true
		}
	}
	var events api.ProjectWorkbenchEvents
	w.call(http.MethodGet, projectWorkbenchPath(w, "events")+fmt.Sprintf("&afterCursor=%d&limit=200", d.Cursor), nil, 200, &events)
	if events.ResetRequired {
		t.Fatal("valid live project cursor requested reset")
	}
	for _, event := range events.Events {
		if event.SchemaVersion != 1 || event.ScopeKey != s.Scope.Key || event.ProjectSequence != d.Cursor+1 {
			t.Fatalf("D event gap or scope mismatch: after=%d event=%+v", d.Cursor, event)
		}
		d.Cursor = event.ProjectSequence
		d.Events++
		if len(event.Type) >= 9 && event.Type[:9] == "dispatch." {
			d.DispatchEvents = true
		}
		if event.ThreadID != "" && event.Type != "projection.updated" && !strings.HasPrefix(event.Type, "dispatch.") {
			d.RunnerEvents = true
		}
	}
	if events.NextCursor != d.Cursor {
		t.Fatal("D resume cursor differs from delivered event sequence")
	}
	d.Snapshot = s
}

func assertProjectDCompleted(t *testing.T, w *dispatchRunnerWire, e *projectRealEvidence) {
	t.Helper()
	if e.Workbench == nil {
		return
	}
	d := e.Workbench
	observeProjectD(t, w, e, true)
	if !d.QueuedSeen || d.MaxBusy != 1 || !d.DispatchEvents || !d.RunnerEvents || len(d.Snapshot.WorkItems) != 2 {
		t.Fatalf("real WIP/source proof missing: queued=%v max=%d dispatch=%v runner=%v items=%d", d.QueuedSeen, d.MaxBusy, d.DispatchEvents, d.RunnerEvents, len(d.Snapshot.WorkItems))
	}
	if d.Snapshot.Analytics.Tokens.InputTokens+d.Snapshot.Analytics.Tokens.OutputTokens <= 0 {
		t.Fatal("real runtime token usage missing")
	}
	if d.Snapshot.Analytics.Cost.Status == "unknown" && d.Snapshot.Analytics.Cost.KnownAmountUSD != nil {
		t.Fatal("unknown runtime cost was converted to a number")
	}
	for _, thread := range d.Snapshot.Threads {
		detail, err := w.runner.app.GetConversation(t.Context(), w.runner.owner, "workspace", thread.ID)
		if err != nil || len(detail.Turns) != 1 {
			t.Fatalf("managed work executed more than once: thread=%s turns=%d err=%v", thread.ID, len(detail.Turns), err)
		}
	}
	old := d.Snapshot
	w.runner.stop()
	w.runner.start()
	observeProjectD(t, w, e, true)
	if d.Snapshot.SourceCursor < old.SourceCursor || len(d.Snapshot.Threads) != 2 || d.Snapshot.Analytics.Tokens != old.Analytics.Tokens {
		t.Fatal("Runner restart lost source/analytics facts")
	}
	d.RestartRecovered = true
	var empty api.ProjectAnalytics
	w.call(http.MethodGet, projectWorkbenchPath(w, "analytics")+"&from=2000-01-01T00:00:00Z&to=2000-01-02T00:00:00Z", nil, 200, &empty)
	if empty.Tokens.InputTokens+empty.Tokens.OutputTokens != 0 {
		t.Fatal("historic window included current usage")
	}
}

// browserProjectDSession 仅将短命隔离会话传给本机浏览器代理；不写入版本库证据。
func browserProjectDSession(t *testing.T, w *dispatchRunnerWire) {
	t.Helper()
	if os.Getenv("FUSION_PROJECT_REAL_PHASE_D") != "1" || os.Getenv("FUSION_PROJECT_D_BROWSER_HOLD") == "" {
		return
	}
	u, err := url.Parse(w.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := struct {
		URL                                          string         `json:"url"`
		Cookies                                      []*http.Cookie `json:"cookies"`
		WorkspaceID, ProjectID, ParentConversationID string
	}{w.server.URL, w.server.Client().Jar.Cookies(u), "workspace", w.project.ID, w.parent.ID}
	raw, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("FUSION_PROJECT_D_BROWSER_HOLD")
	if err = os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path); _ = os.Remove(path + ".done") })
}

func waitProjectDBrowser(t *testing.T, w *dispatchRunnerWire) {
	t.Helper()
	path := os.Getenv("FUSION_PROJECT_D_BROWSER_HOLD")
	if path == "" {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	deadline := time.NewTimer(15 * time.Minute)
	defer deadline.Stop()
	t.Log("真实业务完成，隔离HTTP会话等待浏览器验收")
	for {
		if _, err := os.Stat(path + ".done"); err == nil {
			return
		}
		_ = w.runner.app.ReconcileProjectWorkbenches(t.Context())
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("real browser verification did not finish")
		case <-t.Context().Done():
			t.Fatal("browser session cancelled")
		}
	}
}

func writeProjectDEvidence(t *testing.T, e *projectRealEvidence) {
	if e.Workbench == nil {
		return
	}
	directory := os.Getenv("FUSION_PROJECT_REAL_E2E_OUTPUT")
	if directory == "" {
		return
	}
	directory = filepath.Join(directory, filepath.Base(t.Name()))
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Error(err)
		return
	}
	raw, err := json.MarshalIndent(e.Workbench, "", "  ")
	if err == nil {
		err = os.WriteFile(filepath.Join(directory, "phase-d.json"), raw, 0o600)
	}
	if err != nil {
		t.Error(err)
	}
}
