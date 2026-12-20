package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/recoverytest"
)

type recoveryRunner struct {
	*fakeRunner
	mu           sync.Mutex
	calls        []runnerport.ApplyCommandRequest
	lookups      []runnerport.ApplyCommandRequest
	receipts     map[string]runnerport.Execution
	loseResponse bool
	unavailable  bool
	commandError error
}

func (r *recoveryRunner) ApplyCommand(_ context.Context, in runnerport.ApplyCommandRequest) (runnerport.Execution, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, in)
	if r.commandError != nil {
		return runnerport.Execution{}, r.commandError
	}
	if r.unavailable {
		return runnerport.Execution{}, context.DeadlineExceeded
	}
	if result, ok := r.receipts[in.IdempotencyKey]; ok {
		return result, nil
	}
	command := in.Command.(runnerport.ResumeStageCommand)
	result := runnerport.Execution{TaskID: in.TaskID, WorkspaceID: in.WorkspaceID, RuntimeGeneration: uint64(command.ExpectedRuntimeGeneration), ExecutionGeneration: command.ExpectedExecutionGeneration + 1, Checkpoint: testResumeCheckpoint()}
	r.receipts[in.IdempotencyKey] = result
	if r.loseResponse {
		r.loseResponse = false
		return runnerport.Execution{}, context.DeadlineExceeded
	}
	return result, nil
}
func (r *recoveryRunner) requests() []runnerport.ApplyCommandRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runnerport.ApplyCommandRequest(nil), r.calls...)
}

func resumeRecoveryFixture(t *testing.T) (*Manager, *recoveryRunner, *recoverytest.Store, *atomic.Bool, *atomic.Uint64) {
	t.Helper()
	runner := &recoveryRunner{fakeRunner: &fakeRunner{snapshot: TaskSnapshot{RuntimeGeneration: 3, ExecutionGeneration: 4}}, receipts: map[string]runnerport.Execution{}}
	journal := recoverytest.New()
	revoked := &atomic.Bool{}
	credential := &atomic.Uint64{}
	credential.Store(7)
	record := normalizePersistedRecord(persistedRecord{TaskID: "task-recover-command", WorkspaceID: "w", RuntimeGeneration: 3, ActiveExecutionGeneration: 4, Request: CreateRequest{CreatedByUserID: "owner", Repository: "org/repo", Git: GitSelection{BaseRevision: "base-frozen"}}})
	ctx, cancel := context.WithCancel(t.Context())
	manager := &Manager{ctx: ctx, cancel: cancel, records: map[string]persistedRecord{record.TaskID: record}, routes: map[string]*route{record.TaskID: {workspaceID: "w", runner: runner}}, repository: newMemoryRecordRepository(record), recoveries: journal,
		authorizeCreation: func(ctx context.Context, request CreateRequest) (context.Context, error) {
			if revoked.Load() {
				return ctx, taskpolicy.ErrForbidden
			}
			return ctx, nil
		},
		resolveGit: func(_ context.Context, actor, repository string, selection *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			if actor != "owner" {
				return gitconnector.ResolvedCredential{}, errors.New("wrong credential owner")
			}
			if selection != nil && (selection.ConnectorID != "git-fixed" || selection.ConnectorRevision != 9) {
				return gitconnector.ResolvedCredential{}, errors.New("connector selection was not frozen")
			}
			return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{ConnectorID: "git-fixed", ConnectorRevision: 9, CredentialRevision: credential.Load(), Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}, Secret: "renewed-secret"}, nil
		},
	}
	t.Cleanup(func() { cancel(); manager.wg.Wait() })
	return manager, runner, journal, revoked, credential
}
func resumeInput() ResumeStageInput {
	return ResumeStageInput{WorkspaceID: "w", TaskID: "task-recover-command", WorkNodeID: "code", CreatedByUserID: "operator", CommandID: "resume-fixed", Text: "补齐并发测试"}
}
func resumeKey() recovery.Key {
	return recovery.Key{WorkspaceID: "w", Kind: workflowRecoveryKind, RunID: "task-recover-command", CommandID: "resume-fixed"}
}

// 第一次Runner实际完成但响应丢失；重复请求沿用原directive、命令与期望代次，刷新凭据不改变冻结Git身份。
func TestResumeRecoveryLostResponseReusesIntentAndRefreshesCredential(t *testing.T) {
	manager, runner, journal, _, credential := resumeRecoveryFixture(t)
	runner.loseResponse = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	pending, err := journal.Get(t.Context(), resumeKey())
	if err != nil || pending.Status != "pending" {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	if strings.Contains(string(pending.Payload), "renewed-secret") {
		t.Fatal("secret persisted in recovery intent")
	}
	credential.Store(8)
	// 当前读模型变更不能改写已接受命令的base。
	manager.mu.Lock()
	record := manager.records[resumeInput().TaskID]
	record.Request.Git.BaseRevision = "base-later"
	manager.records[record.TaskID] = record
	manager.mu.Unlock()
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	calls := runner.requests()
	if len(calls) != 1 {
		t.Fatalf("replayed command calls=%d", len(calls))
	}
	first := calls[0].Command.(runnerport.ResumeStageCommand)
	runner.mu.Lock()
	query := runner.lookups[len(runner.lookups)-1]
	runner.mu.Unlock()
	frozen := query.Command.(runnerport.ResumeStageCommand)
	if query.IdempotencyKey != calls[0].IdempotencyKey || first.ExpectedExecutionGeneration != 4 || frozen.ExpectedExecutionGeneration != 4 || !reflect.DeepEqual(first.Directive, frozen.Directive) {
		t.Fatalf("recovery identity changed: first=%+v query=%+v", first, frozen)
	}
	if first.Git.CredentialRevision != 7 || frozen.Git.CredentialRevision != 0 || frozen.Git.ConnectorRevision != 9 || frozen.Git.BaseRevision != "base-frozen" || frozen.Publish.GitToken != "" {
		t.Fatalf("query used live credential or changed Git identity: %+v", frozen)
	}
	applied, err := journal.Get(t.Context(), resumeKey())
	if err != nil || applied.Status != "applied" {
		t.Fatalf("applied=%+v err=%v", applied, err)
	}
	var receipt struct {
		Generation uint64 `json:"generation"`
	}
	if json.Unmarshal(applied.Receipt, &receipt) != nil || receipt.Generation != 5 {
		t.Fatalf("receipt=%s", applied.Receipt)
	}
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil || len(runner.requests()) != 1 {
		t.Fatalf("completed command replayed: %v", err)
	}
	changed := resumeInput()
	changed.Text = "different"
	if err := manager.ResumeStage(t.Context(), changed); err == nil {
		t.Fatal("changed body reused command")
	}
}

func TestResumeRecoveryWorkerContinuesPendingAfterTransientFailure(t *testing.T) {
	manager, runner, journal, _, _ := resumeRecoveryFixture(t)
	runner.unavailable = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	runner.unavailable = false
	runner.mu.Unlock()
	manager.wg.Add(1)
	go manager.runRecoveryCommands()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		command, err := journal.Get(t.Context(), resumeKey())
		if err != nil {
			t.Fatal(err)
		}
		if command.Status == "applied" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("background worker did not recover pending command")
		case <-ticker.C:
		}
	}
	if len(runner.requests()) != 2 {
		t.Fatalf("dispatch count=%d", len(runner.requests()))
	}
}

func TestResumeRecoveryRejectsRevokedAuthorizationBeforeRetry(t *testing.T) {
	manager, runner, journal, revoked, _ := resumeRecoveryFixture(t)
	runner.unavailable = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	revoked.Store(true)
	if err := manager.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("revocation=%v", err)
	}
	command, err := journal.Get(t.Context(), resumeKey())
	if err != nil || command.Status != "rejected" || command.Failure != "forbidden" || len(runner.requests()) != 1 {
		t.Fatalf("command=%+v calls=%d err=%v", command, len(runner.requests()), err)
	}
}

func TestResumeRecoveryRechecksCredentialOwnerPermission(t *testing.T) {
	manager, runner, journal, _, _ := resumeRecoveryFixture(t)
	runner.unavailable = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	var checked []string
	manager.authorizeCreation = func(ctx context.Context, in CreateRequest) (context.Context, error) {
		checked = append(checked, in.CreatedByUserID)
		if in.CreatedByUserID == "owner" {
			return ctx, taskpolicy.ErrForbidden
		}
		return ctx, nil
	}
	if err := manager.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("owner revocation=%v", err)
	}
	if !reflect.DeepEqual(checked, []string{"operator", "owner"}) || len(runner.requests()) != 1 {
		t.Fatalf("checked=%v dispatched=%d", checked, len(runner.requests()))
	}
	command, err := journal.Get(t.Context(), resumeKey())
	if err != nil || command.Failure != "forbidden" {
		t.Fatalf("command=%+v err=%v", command, err)
	}
}

func TestResumeRecoveryUnavailableRouteStaysPendingAndBlocksCancel(t *testing.T) {
	manager, runner, _, _, _ := resumeRecoveryFixture(t)
	runner.unavailable = true
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	manager.routes[resumeInput().TaskID].runner = nil
	status, err := manager.RecoveryStatus(t.Context(), "w", resumeInput().TaskID, "resume-fixed")
	if err != nil || status.Status != "pending" || status.ExpectedGeneration != 4 {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	if err := manager.CancelTask(t.Context(), "w", resumeInput().TaskID, "operator", "stop"); !errors.Is(err, ErrStageNotResumable) {
		t.Fatalf("cancel bypassed pending recovery: %v", err)
	}
	if _, err := manager.RecoveryStatus(t.Context(), "other", resumeInput().TaskID, "resume-fixed"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("cross-workspace status=%v", err)
	}
	manager.routes[resumeInput().TaskID].runner = runner
	runner.unavailable = false
	if err := manager.ResumeStage(t.Context(), resumeInput()); err != nil {
		t.Fatal(err)
	}
	status, err = manager.RecoveryStatus(t.Context(), "w", resumeInput().TaskID, "resume-fixed")
	if err != nil || status.Status != "applied" || len(runner.requests()) != 2 {
		t.Fatalf("status=%+v err=%v", status, err)
	}
}

func TestResumeRecoveryPermanentRejectionPreservesDomainError(t *testing.T) {
	for _, test := range []struct {
		name        string
		runnerError error
		want        error
	}{
		{"side_effect_confirmation_required", runnerport.ErrSideEffectConfirmationRequired, ErrSideEffectConfirmationRequired},
		{"resume_blocked", runnerport.ErrResumeBlocked, ErrResumeBlocked},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, runner, journal, _, _ := resumeRecoveryFixture(t)
			runner.commandError = test.runnerError
			for attempt := range 2 {
				if err := manager.ResumeStage(t.Context(), resumeInput()); !errors.Is(err, test.want) {
					t.Fatalf("attempt %d: got %v, want %v", attempt, err, test.want)
				}
			}
			command, err := journal.Get(t.Context(), resumeKey())
			if err != nil || command.Status != "rejected" || command.Failure != test.name {
				t.Fatalf("command=%+v err=%v", command, err)
			}
			pending, err := journal.Pending(t.Context(), workflowRecoveryKind, 100)
			if err != nil || len(pending) != 0 {
				t.Fatalf("permanent rejection remained in worker queue: %+v, %v", pending, err)
			}
			if len(runner.requests()) != 1 {
				t.Fatalf("permanent rejection dispatched %d times", len(runner.requests()))
			}
		})
	}
}
