package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type automationRunStub struct {
	stubAgentRuns
	flows     []agents.FlowOverview
	calls     int
	text, key string
	revision  uint64
	subject   string
}

func (s *automationRunStub) ListFlows(context.Context, iam.Principal, string) ([]agents.FlowOverview, error) {
	return s.flows, nil
}
func (s *automationRunStub) Invoke(_ context.Context, p iam.Principal, workspace, id string, revision uint64, input map[string]any, key string) (automation.Run, error) {
	if !p.CanAccessWorkspace(workspace) {
		return automation.Run{}, agents.ErrForbidden
	}
	s.calls++
	s.subject = p.SubjectID
	s.text, _ = input["request"].(string)
	s.key = key
	s.revision = revision
	run := larkAgentsRun(workspace)
	run.DefinitionID = id
	return run, nil
}

func automationMessageInput(raw, key string) bot.Input {
	return bot.Input{Command: "automation", Args: []string{raw}, IdempotencyKey: key,
		PlatformBotID: "platform-bot-test", Event: &bot.Event{Provider: "lark", TenantID: "tenant", ChatID: "chat", MessageID: key}}
}

func processAutomationMessage(t *testing.T, b *larkPlatformBackend, actor bot.Actor, session bot.Session, input bot.Input) (bot.Result, error) {
	t.Helper()
	b.AutomationSource = &automationSourceFixture{active: true}
	prepared, err := b.Process(t.Context(), actor, session, input)
	if err != nil || prepared.Operation == nil {
		return prepared, err
	}
	return b.AdvanceOperation(t.Context(), actor, prepared.Session, *prepared.Operation)
}

func (s *automationRunStub) InvokeFromMessage(ctx context.Context, p iam.Principal, workspace, id string, revision uint64, input map[string]any, key string, origin *automation.MessageOrigin) (automation.Run, error) {
	return s.Invoke(ctx, p, workspace, id, revision, input, key)
}

func TestNativeAutomationStartsAsSpeakerWithRawInputAndExistingRunCard(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	rev := uint64(1)
	runs := &automationRunStub{flows: []agents.FlowOverview{{ID: "security-scan", Name: "安全扫描", PublishedRevision: &rev}}}
	backend.AgentRuns = runs
	raw := "run security-scan 检查 \"RUM SDK\"\n不要改代码"
	result, err := processAutomationMessage(t, backend, actor, session, automationMessageInput(raw, "stable-message"))
	if err != nil {
		t.Fatal(err)
	}
	if runs.text != "检查 \"RUM SDK\"\n不要改代码" || runs.key != "stable-message" || runs.revision != rev || !result.Acknowledge || result.Execution == nil || len(result.AgentRuns) != 0 || !result.PlainText {
		t.Fatalf("bad accepted result: %#v", result)
	}
	if result.Session.AutomationID != "security-scan" || result.Session.Mode != larkModeFusionAgents {
		t.Fatal("selection lost")
	}
	result, err = processAutomationMessage(t, backend, actor, result.Session, automationMessageInput("run security-scan 再检查依赖", "second"))
	if err != nil || runs.text != "再检查依赖" {
		t.Fatalf("selected flow follow-up: %v", err)
	}
	session = result.Session
	session.Group = true
	session.Provider = "lark"
	session.TenantID = "tenant"
	session.ChatID = "group"
	if err := backend.CanDeliver(t.Context(), actor, session); err != nil {
		t.Fatal(err)
	}
}

func TestNativeAutomationBusyDoesNotPretendToStart(t *testing.T) {
	t.Parallel()
	backend, _, session := newLarkAgentsBackend(t)
	result, err := backend.automationFailure(session, agents.ErrConflict)
	if err != nil || result.Execution != nil || result.Acknowledge || result.Text == "" {
		t.Fatal("busy admission must reply without starting or acknowledging a Run")
	}
}

func TestNativeAutomationPollReturnsRealStateAndRespectsRevocation(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	principal, err := backend.Identity.ResolveActivePrincipal(t.Context(), actor.UserID)
	if err != nil {
		t.Fatal(err)
	}
	run := larkAgentsRun(session.WorkspaceID)
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}}
	execution := bot.Execution{ID: run.ID, WorkspaceID: run.WorkspaceID}
	progress, err := backend.pollAutomation(t.Context(), principal, execution)
	if err != nil || progress.Done || progress.Text == "" {
		t.Fatalf("running poll: %#v %v", progress, err)
	}
	run.Status = "succeeded"
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}}
	complete, err := backend.pollAutomation(t.Context(), principal, execution)
	if err != nil || !complete.Done || complete.Text == "" {
		t.Fatalf("terminal poll: %#v %v", complete, err)
	}
	run.Nodes = []automation.NodeResult{{ID: "execute", Status: automation.NodeSucceeded, Output: map[string]any{"result": "无新交付", "notify": false}}}
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}}
	if idle, err := backend.pollAutomation(t.Context(), principal, execution); err != nil || !idle.Done || idle.Text != "" {
		t.Fatalf("idle poll must finish without a message: %#v %v", idle, err)
	}
	if text := larkAgentRunResult(run); !strings.Contains(text, "无新交付") {
		t.Fatal("explicit result lookup must remain available")
	}
	execution.WorkspaceID = "revoked"
	if _, err := backend.pollAutomation(t.Context(), principal, execution); !errors.Is(err, bot.ErrUnauthorized) {
		t.Fatal("poll ignored revoked workspace")
	}
}

func TestNativeAutomationAdmissionErrorsDoNotAcknowledgeOrStart(t *testing.T) {
	t.Parallel()
	backend, _, session := newLarkAgentsBackend(t)
	for _, failure := range []error{agents.ErrInvalid, agents.ErrNotFound, agents.ErrConflict, agents.ErrForbidden, agents.ErrUnavailable} {
		result, err := backend.automationFailure(session, failure)
		if result.Acknowledge || result.Execution != nil {
			t.Fatal("refused admission looked accepted")
		}
		if errors.Is(failure, agents.ErrForbidden) && !errors.Is(err, bot.ErrUnauthorized) {
			t.Fatal("lost authorization failure")
		}
		if errors.Is(failure, agents.ErrUnavailable) && !errors.Is(err, failure) {
			t.Fatal("lost transient failure")
		}
	}
	if _, err := (&larkAgentRunBridge{}).ListFlows(t.Context(), iam.Principal{}, "w"); !errors.Is(err, agents.ErrUnavailable) {
		t.Fatal("unbound bridge silently listed flows")
	}
}

type automationRevisionStore struct {
	agents.Store
	revision uint64
}

func (store *automationRevisionStore) GetRevision(_ context.Context, _, _ string, revision uint64) (automation.Revision, error) {
	store.revision = revision
	return automation.Revision{}, agents.ErrNotFound
}

type automationUnusedWorker struct{ agents.Worker }

func TestNativeAutomationRealBridgeDoesNotReplacePublishedRevisionWithZero(t *testing.T) {
	t.Parallel()
	_, principal := newLarkBackendIdentity(t)
	store := &automationRevisionStore{}
	bridge := &larkAgentRunBridge{service: &agents.Service{Store: store, Workers: automationUnusedWorker{}, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}}}
	_, err := bridge.InvokeFromMessage(t.Context(), principal, principal.WorkspaceIDs[0], "security-scan", 42, nil, "message", nil)
	if !errors.Is(err, agents.ErrNotFound) || store.revision != 42 {
		t.Fatalf("published revision lost before actual service: revision=%d error=%v", store.revision, err)
	}
}

func TestNativeAutomationHookPrecedesSharedGroupConversation(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"/automation security-scan 检查", "/automations", "/status", "/result"} {
		store := &platformChannelStore{lookup: bot.Route{RootID: "message", Threaded: true}}
		channel := &larkPlatformChannel{store: store}
		input := platformInbound(conversation.ChatTypeGroup, command)
		input.MentionedBot = true
		_, handled, err := channel.hook(larkChannelBootstrap{})(t.Context(), input)
		if err != nil || !handled || len(store.enqueued) != 1 || store.enqueued[0].MessageID != input.ExternalMessageID {
			t.Fatalf("native command entered unrelated shared conversation: %s %v", command, err)
		}
	}
}

type automationAckBackend struct {
	bot.Backend
	actor      bot.Actor
	resolveErr error
	deliverErr error
}

func (b automationAckBackend) Resolve(context.Context, bot.Event) (bot.Actor, error) {
	return b.actor, b.resolveErr
}

func (b automationAckBackend) CanDeliver(context.Context, bot.Actor, bot.Session) error {
	return b.deliverErr
}

type automationAckTransport struct {
	imgateway.ReplySender
	messages []string
}

func (sender *automationAckTransport) Acknowledge(_ context.Context, reply imgateway.Reply) error {
	sender.messages = append(sender.messages, reply.ReplyTo)
	return nil
}

func TestNativeAutomationAcknowledgementRechecksCurrentSpeakerAndAccess(t *testing.T) {
	t.Parallel()
	sender := &automationAckTransport{}
	backend := automationAckBackend{actor: bot.Actor{UserID: "speaker"}}
	guard := larkPlatformGuard{Backend: backend, sender: sender}
	reply := bot.Reply{Session: &bot.Session{UserID: "speaker"}, ReplyTo: "original-message"}
	if err := guard.Acknowledge(t.Context(), reply); err != nil || len(sender.messages) != 1 || sender.messages[0] != "original-message" {
		t.Fatal("authorized original message not acknowledged")
	}
	for _, refusal := range []automationAckBackend{{actor: bot.Actor{UserID: "another"}}, {resolveErr: bot.ErrUnauthorized}, {actor: backend.actor, deliverErr: bot.ErrUnauthorized}} {
		guard.Backend = refusal
		if err := guard.Acknowledge(t.Context(), reply); err == nil || len(sender.messages) != 1 {
			t.Fatal("revoked or mismatched actor acknowledged")
		}
	}
	reply.Session = nil
	if err := guard.Acknowledge(t.Context(), reply); err == nil {
		t.Fatal("unbound acknowledgement accepted")
	}
}
