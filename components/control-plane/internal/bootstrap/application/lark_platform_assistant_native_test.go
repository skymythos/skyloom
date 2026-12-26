package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type nativeAssistantModels struct {
	repository *chattest.MemoryRepository
	stubWorkspaceModels
	selected    []workspaceagent.ConversationType
	unavailable bool
}

func (m *nativeAssistantModels) ForConversation(kind workspaceagent.ConversationType) workspaceagent.ModelResolver {
	m.selected = append(m.selected, kind)
	return nativeAssistantPersonalModels{models: m}
}

type nativeAssistantPersonalModels struct{ models *nativeAssistantModels }

func (m nativeAssistantPersonalModels) Lock(ctx context.Context) (workspaceagent.ModelLock, error) {
	if m.models.unavailable {
		return workspaceagent.ModelLock{}, workspaceagent.ErrPersonalCredentialUnavailable
	}
	lock, err := m.models.Lock(ctx)
	p, _ := iam.PrincipalFromContext(ctx)
	lock.CredentialUserID = p.SubjectID
	return lock, err
}
func (m nativeAssistantPersonalModels) LockDefaultForRuntime(ctx context.Context, _ string) (workspaceagent.ModelLock, error) {
	return m.Lock(ctx)
}
func (m nativeAssistantPersonalModels) Resolve(ctx context.Context, lock workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return m.models.Resolve(ctx, lock)
}

type forbiddenInlineAssistant struct{ calls int }

func (a *forbiddenInlineAssistant) Respond(context.Context, botchannel.Actor, botchannel.Session, string) (string, error) {
	a.calls++
	return "", errors.New("inline platform model must not run")
}

func nativeAssistantBackend(t *testing.T) (*larkPlatformBackend, iam.Principal, *nativeAssistantModels, *forbiddenInlineAssistant) {
	t.Helper()
	identity, principal := newLarkBackendIdentity(t)
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(stubPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	models := &nativeAssistantModels{repository: repository}
	app, err := workspaceagent.NewApplication(service, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatal(err)
	}
	if err = app.SetConversationWorkspace(stubConversationWorkspace{}); err != nil {
		t.Fatal(err)
	}
	app.ValidateRuntimeTarget = func(ctx context.Context, _ iam.Principal, _, _, _ string) error {
		machine, _ := executionenvironment.Selected(ctx)
		if machine != "" {
			return workspaceagent.ErrAgentServerUnavailable
		}
		return nil
	}
	inline := &forbiddenInlineAssistant{}
	return &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: app, Assistant: inline, Now: func() time.Time { return time.Now().UTC() }}}, principal, models, inline
}

func TestNativeDefaultAssistantUsesPersonalAgentSessionAndDurableRetry(t *testing.T) {
	t.Parallel()
	backend, principal, models, inline := nativeAssistantBackend(t)
	actor := botchannel.Actor{UserID: principal.SubjectID}
	session := botchannel.Session{UserID: principal.SubjectID, MachineID: "old-machine", EnvironmentID: "old-environment", ProjectID: "old-project", TargetID: "old-target", History: []botchannel.Message{{Role: "assistant", Text: "old platform text"}}, AssistantTurn: &botchannel.AssistantTurn{State: "completed"}, PlatformAuthority: &botchannel.PlatformAuthority{Fingerprint: "old"}}
	ctx := executionenvironment.WithMachine(t.Context(), "old-machine")
	accepted, err := backend.Process(ctx, actor, session, botchannel.Input{Text: "查询我的平台资源", IdempotencyKey: "native-private-message"})
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Execution == nil || accepted.Execution.Kind != "workspace-turn" || accepted.Assistant != nil || accepted.Session.WorkspaceID != principal.WorkspaceIDs[0] || accepted.Session.EnvironmentID != "" || accepted.Session.ProjectID != "" || accepted.Session.PlatformAuthority != nil || accepted.Session.AssistantTurn != nil || len(accepted.Session.History) != 0 {
		t.Fatalf("accepted=%#v", accepted)
	}
	detail, err := backend.WorkspaceAgent.GetConversation(t.Context(), principal, accepted.Session.WorkspaceID, accepted.Session.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if !defaultNativeConversation(detail, principal.SubjectID) || len(detail.Turns) != 1 || detail.Turns[0].Model.CredentialUserID != principal.SubjectID {
		t.Fatalf("detail=%#v", detail)
	}
	polled, err := backend.Poll(t.Context(), actor, accepted.Session, *accepted.Execution)
	if err != nil || polled.Done {
		t.Fatalf("poll=%#v %v", polled, err)
	}
	turn := detail.Turns[0]
	lease, err := models.repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "native-test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = models.repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, Checkpoint: json.RawMessage(`{}`), FailureCode: "runtime-failed", FailureMessage: "test failure", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed, Data: json.RawMessage(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	retried, err := backend.Process(ctx, actor, accepted.Session, botchannel.Input{Command: "retry", IdempotencyKey: "native-retry"})
	if err != nil || retried.Execution == nil || retried.Execution.ConversationID != accepted.Execution.ConversationID {
		t.Fatalf("retry=%#v %v", retried, err)
	}
	after, err := backend.WorkspaceAgent.GetConversation(t.Context(), principal, turn.WorkspaceID, turn.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	retryTurn, ok := findTurn(after, retried.Execution.ID)
	if !ok || retryTurn.RetrySourceTurnID != turn.ID || retryTurn.Model.CredentialUserID != principal.SubjectID || inline.calls != 0 {
		t.Fatalf("retry turn=%#v inline=%d", retryTurn, inline.calls)
	}
	for _, kind := range models.selected {
		if kind != workspaceagent.ConversationTypeAgentSession {
			t.Fatalf("platform model selected: %s", kind)
		}
	}
}

func TestNativeDefaultAssistantMissingExecutorFailsClosed(t *testing.T) {
	t.Parallel()
	backend, principal, _, inline := nativeAssistantBackend(t)
	backend.WorkspaceAgent = nil
	_, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "help", IdempotencyKey: "missing-executor"})
	if !errors.Is(err, errLarkPlatformBackendInvalid) || inline.calls != 0 {
		t.Fatalf("error=%v inline=%d", err, inline.calls)
	}
}

func TestNativeDefaultAssistantMissingPersonalKeyNeverFallsBack(t *testing.T) {
	t.Parallel()
	backend, principal, models, inline := nativeAssistantBackend(t)
	models.unavailable = true
	_, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "help", IdempotencyKey: "missing-key"})
	if !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) || inline.calls != 0 {
		t.Fatalf("error=%v inline=%d", err, inline.calls)
	}
}

func TestNativeDefaultAssistantMultipleWorkspacesRequiresSelection(t *testing.T) {
	t.Parallel()
	backend, p, _, inline := nativeAssistantBackend(t)
	_, err := backend.Identity.CreateWorkspace(t.Context(), p, iam.CreateWorkspaceInput{OrganizationID: p.Memberships[0].OrganizationID, Name: "another", Region: "test"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := backend.Process(t.Context(), botchannel.Actor{UserID: p.SubjectID}, botchannel.Session{UserID: p.SubjectID}, botchannel.Input{Text: "help", IdempotencyKey: "ambiguous-workspace"})
	if err != nil || result.Execution != nil || !strings.Contains(result.Text, "/workspace") || inline.calls != 0 {
		t.Fatalf("result=%#v %v", result, err)
	}
}

func TestNativeDefaultAssistantPreservesLegacyPendingTurn(t *testing.T) {
	t.Parallel()
	backend, p, _, inline := nativeAssistantBackend(t)
	for _, state := range []string{"running", "confirmation_required", "executing", "reporting"} {
		t.Run(state, func(t *testing.T) {
			turn := &botchannel.AssistantTurn{ID: "old-turn", ReplyID: "old-reply", State: state, Version: 4, Text: "old pending", Pending: &botchannel.AssistantPreparedOperation{ID: "old-confirmation"}}
			result, err := backend.Process(t.Context(), botchannel.Actor{UserID: p.SubjectID}, botchannel.Session{UserID: p.SubjectID, AssistantTurn: turn}, botchannel.Input{Text: "new instruction", IdempotencyKey: "new-message"})
			if err != nil || result.Execution != nil || result.Session.AssistantTurn != turn || result.ReplyID != "old-reply" || result.Assistant.State != state || inline.calls != 0 {
				t.Fatalf("result=%#v %v", result, err)
			}
		})
	}
}

func TestNativeDefaultAssistantDoesNotReuseLegacyAssistantChat(t *testing.T) {
	t.Parallel()
	backend, p, _, inline := nativeAssistantBackend(t)
	old, err := backend.WorkspaceAgent.SubmitTurn(t.Context(), p, workspaceagent.SubmitTurnRequest{WorkspaceID: p.WorkspaceIDs[0], ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "old inline", IdempotencyKey: "old-chat"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := backend.Process(t.Context(), botchannel.Actor{UserID: p.SubjectID}, botchannel.Session{UserID: p.SubjectID, WorkspaceID: p.WorkspaceIDs[0], ConversationID: old.Conversation.ID}, botchannel.Input{Text: "new native", IdempotencyKey: "new-native-chat"})
	if err != nil || result.Execution == nil || result.Session.ConversationID == old.Conversation.ID || inline.calls != 0 {
		t.Fatalf("result=%#v %v", result, err)
	}
}

type coldNativeAssistantRepo struct {
	*chattest.MemoryRepository
	getErr  error
	listErr error
	listed  []workspaceagent.Conversation
}

func (r *coldNativeAssistantRepo) GetConversation(ctx context.Context, userID, workspaceID, conversationID string) (workspaceagent.ConversationDetail, error) {
	if r.getErr != nil {
		return workspaceagent.ConversationDetail{}, r.getErr
	}
	return r.MemoryRepository.GetConversation(ctx, userID, workspaceID, conversationID)
}

func (r *coldNativeAssistantRepo) ListConversations(ctx context.Context, userID, workspaceID string, kind workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	if r.listed != nil {
		return r.listed, nil
	}
	return r.MemoryRepository.ListConversations(ctx, userID, workspaceID, kind)
}

func newColdNativeAssistantBackend(t *testing.T, repo *coldNativeAssistantRepo) (*larkPlatformBackend, iam.Principal) {
	t.Helper()
	identity, principal := newLarkBackendIdentity(t)
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(stubPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	models := &nativeAssistantModels{repository: repo.MemoryRepository}
	app, err := workspaceagent.NewApplication(service, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity:       identity,
		WorkspaceAgent: app,
		Assistant:      &forbiddenInlineAssistant{},
		Now:            func() time.Time { return time.Now().UTC() },
	}}
	return backend, principal
}

func TestPrepareNativeAssistantColdContinuation(t *testing.T) {
	t.Parallel()
	newCase := func(getErr, listErr error, listedFor func(iam.Principal, string) []workspaceagent.Conversation) (*larkPlatformBackend, iam.Principal, string) {
		repo := &coldNativeAssistantRepo{
			MemoryRepository: chattest.NewMemoryRepository(),
			getErr:           getErr,
			listErr:          listErr,
		}
		backend, principal := newColdNativeAssistantBackend(t, repo)
		ws := principal.WorkspaceIDs[0]
		if listedFor != nil {
			repo.listed = listedFor(principal, ws)
		}
		return backend, principal, ws
	}

	t.Run("keeps cached default native conversation when sandbox unavailable or waking", func(t *testing.T) {
		for _, getErr := range []error{workspaceagent.ErrAgentServerUnavailable, workspaceagent.ErrSandboxWaking} {
			backend, principal, ws := newCase(getErr, nil, func(p iam.Principal, w string) []workspaceagent.Conversation {
				return []workspaceagent.Conversation{{
					ID: "chat-native-1", UserID: p.SubjectID, WorkspaceID: w,
					Type: workspaceagent.ConversationTypeAgentSession, AgentBotID: "assistant",
				}}
			})
			session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: ws, ConversationID: "chat-native-1"}
			prepared, err := backend.prepareNativeAssistant(t.Context(), session, principal, "")
			if err != nil || prepared.ConversationID != "chat-native-1" {
				t.Fatalf("getErr=%v prepared=%#v err=%v", getErr, prepared, err)
			}
		}
	})

	t.Run("resets project-bound or missing cached conversation when offline", func(t *testing.T) {
		cases := []struct {
			name      string
			convID    string
			listedFor func(iam.Principal, string) []workspaceagent.Conversation
		}{
			{
				name:   "project bound",
				convID: "chat-proj-1",
				listedFor: func(p iam.Principal, w string) []workspaceagent.Conversation {
					return []workspaceagent.Conversation{{
						ID: "chat-proj-1", UserID: p.SubjectID, WorkspaceID: w,
						Type: workspaceagent.ConversationTypeAgentSession, AgentBotID: "assistant", ProjectID: "proj-1",
					}}
				},
			},
			{
				name:   "cache miss",
				convID: "chat-missing",
				listedFor: func(iam.Principal, string) []workspaceagent.Conversation {
					return []workspaceagent.Conversation{}
				},
			},
		}
		for _, tc := range cases {
			backend, principal, ws := newCase(workspaceagent.ErrAgentServerUnavailable, nil, tc.listedFor)
			session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: ws, ConversationID: tc.convID, RuntimeID: "pi"}
			prepared, err := backend.prepareNativeAssistant(t.Context(), session, principal, "")
			if err != nil || prepared.ConversationID != "" || prepared.RuntimeID != "" {
				t.Fatalf("%s: prepared=%#v err=%v", tc.name, prepared, err)
			}
		}
	})

	t.Run("returns ErrAgentServerUnavailable when faulted and directory unavailable", func(t *testing.T) {
		backend, principal, ws := newCase(workspaceagent.ErrAgentServerUnavailable, workspaceagent.ErrAgentServerUnavailable, nil)
		session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: ws, ConversationID: "chat-native-1"}
		if _, err := backend.prepareNativeAssistant(t.Context(), session, principal, ""); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
			t.Fatalf("expected ErrAgentServerUnavailable, got %v", err)
		}
	})

	t.Run("does not reset conversation on retry when offline", func(t *testing.T) {
		backend, principal, ws := newCase(workspaceagent.ErrAgentServerUnavailable, nil, func(p iam.Principal, w string) []workspaceagent.Conversation {
			return []workspaceagent.Conversation{{
				ID: "chat-native-1", UserID: p.SubjectID, WorkspaceID: w,
				Type: workspaceagent.ConversationTypeAgentSession, AgentBotID: "assistant",
			}}
		})
		session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: ws, ConversationID: "chat-native-1"}
		if _, err := backend.prepareNativeAssistant(t.Context(), session, principal, "turn-retry-1"); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
			t.Fatalf("expected ErrAgentServerUnavailable on retry, got %v", err)
		}
	})
}

type recordingSelectedMCP struct {
	servers  []native.MCPServer
	err      error
	purposes []string
	users    []string
	ids      []string
}

func (r *recordingSelectedMCP) ResolveSelectedMCP(ctx context.Context, p iam.Principal, _, _ string, sel *artifactruntime.Selection) ([]native.MCPServer, error) {
	r.purposes = append(r.purposes, mcpgateway.BindingPurpose(ctx))
	r.users = append(r.users, p.SubjectID)
	if sel != nil && len(sel.Artifacts) > 0 {
		r.ids = append(r.ids, sel.Artifacts[0].ID)
	}
	if r.err != nil {
		return nil, r.err
	}
	return r.servers, nil
}

func TestNativeDefaultAssistantAutoSelectsPersonalLarkMCPAndSkipsGroup(t *testing.T) {
	t.Parallel()
	backend, principal, models, inline := nativeAssistantBackend(t)
	mcpStub := &recordingSelectedMCP{servers: []native.MCPServer{{CapabilityID: integrations.OfficialMCPID("lark"), CapabilityName: "lark", URL: "https://gateway.example/mcp"}}}
	if err := backend.WorkspaceAgent.SetMCPResolver(mcpStub); err != nil {
		t.Fatal(err)
	}
	actor := botchannel.Actor{UserID: principal.SubjectID}
	session := botchannel.Session{UserID: principal.SubjectID, Provider: "lark"}
	accepted, err := backend.Process(t.Context(), actor, session, botchannel.Input{Text: "查我今天日程", IdempotencyKey: "auto-lark-1"})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := backend.WorkspaceAgent.GetConversation(t.Context(), principal, accepted.Session.WorkspaceID, accepted.Session.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	sel := detail.Turns[0].MCPSelection
	if sel == nil || sel.EnvironmentID != "default" || len(sel.Artifacts) != 1 || sel.Artifacts[0].ID != integrations.OfficialMCPID("lark") {
		t.Fatalf("unexpected MCPSelection: %#v", sel)
	}
	for i := range mcpStub.users {
		if mcpStub.users[i] != principal.SubjectID || mcpStub.purposes[i] != "" {
			t.Fatalf("unexpected caller/purpose: user=%q purpose=%q", mcpStub.users[i], mcpStub.purposes[i])
		}
	}
	lease, err := models.repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "native-lark-test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = models.repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, Checkpoint: json.RawMessage(`{}`), FailureCode: "runtime-failed", FailureMessage: "test failure", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed, Data: json.RawMessage(`{}`)}})
	if err != nil {
		t.Fatal(err)
	}
	retried, err := backend.Process(t.Context(), actor, accepted.Session, botchannel.Input{Command: "retry", IdempotencyKey: "auto-lark-retry"})
	if err != nil || retried.Execution == nil {
		t.Fatalf("retry failed: %#v %v", retried, err)
	}
	after, err := backend.WorkspaceAgent.GetConversation(t.Context(), principal, accepted.Session.WorkspaceID, accepted.Session.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	retryTurn, ok := findTurn(after, retried.Execution.ID)
	if !ok || retryTurn.MCPSelection == nil || retryTurn.MCPSelection.Artifacts[0].ID != integrations.OfficialMCPID("lark") {
		t.Fatalf("retry turn missing lark MCPSelection: %#v", retryTurn)
	}
	if inline.calls != 0 {
		t.Fatalf("inline assistant called %d times", inline.calls)
	}

	if got := integrations.AutoLarkSelectionForPlatformTurn(t.Context(), mcpStub, principal, principal.WorkspaceIDs[0], "lark", "", "lark", true, nil); got != nil {
		t.Fatalf("group turn must not auto-select personal lark MCP: %#v", got)
	}

	mcpStub.err = workspaceagent.ErrCapabilityUnavailable
	fallbackSession := botchannel.Session{UserID: principal.SubjectID, Provider: "lark"}
	fbAccepted, err := backend.Process(t.Context(), actor, fallbackSession, botchannel.Input{Text: "hello", IdempotencyKey: "auto-lark-fallback"})
	if err != nil {
		t.Fatalf("unavailable lark mcp should fallback gracefully: %v", err)
	}
	fbDetail, err := backend.WorkspaceAgent.GetConversation(t.Context(), principal, fbAccepted.Session.WorkspaceID, fbAccepted.Session.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if fbDetail.Turns[0].MCPSelection != nil {
		t.Fatalf("expected nil MCPSelection on graceful fallback, got %#v", fbDetail.Turns[0].MCPSelection)
	}
}
