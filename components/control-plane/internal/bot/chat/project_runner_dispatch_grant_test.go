package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type runnerDispatchGrantFixture struct {
	*workspaceagent.Application
	legacy bool
	calls  int
	err    error
}

func (f *runnerDispatchGrantFixture) PrepareRunnerDispatchScope(_ context.Context, p iam.Principal, run native.RunRequest, accepted api.Accept) (*native.ProjectDispatchAuthority, error) {
	if f.legacy {
		return nil, nil
	}
	return &native.ProjectDispatchAuthority{OrganizationID: workspaceagent.DispatchOrganization(p, run.WorkspaceID), UserID: p.SubjectID, WorkspaceID: run.WorkspaceID, ProjectID: accepted.Conversation.ProjectID, ParentConversationID: run.ConversationID, Epoch: 1}, nil
}

func (f *runnerDispatchGrantFixture) PrepareRunnerDispatchRegistration(_ context.Context, _ iam.Principal, authority native.ProjectDispatchAuthority, source string, _ json.RawMessage) (api.ProjectDispatchRecord, error) {
	f.calls++
	if f.err != nil {
		return api.ProjectDispatchRecord{}, f.err
	}
	return api.ProjectDispatchRecord{Authority: authority, SourceTurn: source}, nil
}

func TestRunnerDispatchGrantAndPrivatePreparation(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "runner", true: "legacy"}[legacy], func(t *testing.T) {
			f := newThreadToolFixture(t)
			policy := &mutableAgentToolPolicy{allowed: true}
			f.app.UseToolPolicy(policy)
			accepted, err := f.app.TurnsForTest().StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ProjectID: f.repo.project.ID, ConversationID: "main", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", Text: "coordinate", IdempotencyKey: "dispatch-grant", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
			if err != nil {
				t.Fatal(err)
			}
			var local api.Accept
			if err = workspaceagent.ConvertLocal(accepted, &local); err != nil {
				t.Fatal(err)
			}
			provider := &runnerDispatchGrantFixture{Application: f.app, legacy: legacy}
			bridge := &sessionAuthorizationBridge{}
			principal := &capabilityPrincipalResolver{principal: f.principal}
			repository := coordinatorCapabilityRepository{localEventRepository: &localEventRepository{Repository: f.repo}, projects: f.repo}
			worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: repository, Principals: principal, SessionCapabilities: bridge, ProjectTools: provider}})
			run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: "main", TurnID: accepted.Turn.ID}
			grant, closeGrant, err := worker.LocalSessionTools(t.Context(), f.principal, run, local, native.SessionToolsDispatchVersion)
			if err != nil {
				t.Fatal(err)
			}
			defer closeGrant()
			if (grant.Dispatch != nil) == legacy {
				t.Fatal("wrong ledger authority")
			}
			for _, name := range []string{native.SessionToolProjectThreadDispatch, native.SessionToolProjectThreadDispatchGet, native.SessionToolProjectThreadDispatchStop} {
				if slices.Contains(grant.Tools, name) == legacy {
					t.Fatalf("wrong grant %s", name)
				}
			}
			if legacy {
				return
			}
			probe := localTool(bridge.tools, native.SessionDispatchPrepareToolName)
			call := agentruntime.RuntimeToolCall{Name: native.SessionDispatchPrepareToolName, WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Arguments: json.RawMessage(`{"workItemId":"work","operationRevision":1,"objective":"fix","acceptanceCriteria":["tests"]}`)}
			if _, err = probe.Execute(t.Context(), call); err != nil || provider.calls != 1 {
				t.Fatalf("prepare: %v", err)
			}
			fullCall := agentruntime.RuntimeToolCall{Name: native.SessionDispatchPrepareToolName, WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Arguments: json.RawMessage(`{"acceptanceCriteria":["tests"],"context":"","dependencies":[],"existingThreadId":"","expectedRevision":0,"modelRef":{"gatewayId":"","model":""},"objective":"fix","operationRevision":1,"priority":50,"repositories":["repositories/skills"],"runtimeId":"pi","title":"","workItemId":"work-full"}`)}
			if _, err = probe.Execute(t.Context(), fullCall); err != nil || provider.calls != 2 {
				t.Fatalf("prepare full responses payload: %v", err)
			}
			policy.allowed = false
			if _, err = probe.Execute(t.Context(), call); err == nil || provider.calls != 2 {
				t.Fatal("revoked tool policy was bypassed")
			}
			policy.allowed = true
			provider.err = workspaceagent.NewDispatchRepositoryErrorForTest(workspaceagent.TestDispatchRepositoryError{Message: "invalid repo", Available: []string{"repo-id/skills"}})
			out, err := probe.Execute(t.Context(), call)
			if err != nil || !strings.Contains(string(out), `"invalid_repository_selection"`) || !strings.Contains(string(out), `"repo-id/skills"`) {
				t.Fatalf("repository rejection=%s err=%v", out, err)
			}
			provider.err = workspaceagent.ErrModelRuntimeUnavailable
			out, err = probe.Execute(t.Context(), call)
			if err != nil || !strings.Contains(string(out), `"model_runtime_unavailable"`) {
				t.Fatalf("model rejection=%s err=%v", out, err)
			}
			provider.err = errors.New("private-db-secret")
			if _, err = probe.Execute(t.Context(), call); err == nil || strings.Contains(err.Error(), "private-db-secret") {
				t.Fatalf("internal error leaked or vanished: %v", err)
			}
		})
	}
}
