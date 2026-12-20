package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestAutomationSelectsPublishedNamesAndRejectsAmbiguity(t *testing.T) {
	t.Parallel()
	rev := uint64(3)
	flows := []automationCandidate{
		{"w", agents.FlowOverview{ID: "scan", Name: "安全 扫描", PublishedRevision: &rev}},
		{"w", agents.FlowOverview{ID: "draft", Name: "未发布"}},
		{"w", agents.FlowOverview{ID: "paused", Name: "暂停", Paused: true, PublishedRevision: &rev}},
	}
	for _, text := range []string{"run 安全 扫描 检查\n  PR  ", "安全 扫描 检查\n  PR  ", "w/scan 检查\n  PR  "} {
		w, id, body, revision := selectAutomationCandidate(flows, text)
		if w != "w" || id != "scan" || body != "检查\n  PR  " || revision != rev {
			t.Fatalf("%q: %s %s %q %d", text, w, id, body, revision)
		}
	}
	flows = append(flows, automationCandidate{"other", flows[0].FlowOverview})
	for _, text := range []string{"run 安全 扫描", "run scan", "run 暂停", "run 未发布", "run 安全", "run scan-other"} {
		if _, id, _, _ := selectAutomationCandidate(flows, text); id != "" {
			t.Fatalf("ambiguous or unavailable flow started: %q", text)
		}
	}
	if _, id, _, _ := selectAutomationCandidate(flows, "run w/scan"); id != "scan" {
		t.Fatal("qualified ID did not disambiguate")
	}
}

func languageAutomationBackend(t *testing.T) (*larkPlatformBackend, bot.Actor, bot.Session, *automationRunStub, *platformAssistantRuntimeFixture) {
	t.Helper()
	b, actor, session := newLarkAgentsBackend(t)
	runtime := &platformAssistantRuntimeFixture{}
	assistant, _, _ := newAssistantFixture(t, runtime)
	b.Assistant = assistant
	b.AutomationSource = &automationSourceFixture{active: true}
	rev := uint64(4)
	runs := &automationRunStub{flows: []agents.FlowOverview{{ID: "scan", Name: "安全扫描", PublishedRevision: &rev}, {ID: "draft", Name: "未发布"}, {ID: "paused", Name: "暂停", Paused: true, PublishedRevision: &rev}}}
	b.AgentRuns = runs
	return b, actor, session, runs, runtime
}

func TestAutomationLanguageFreezesTargetBeforeAnyExecution(t *testing.T) {
	t.Parallel()
	b, actor, session, runs, runtime := languageAutomationBackend(t)
	runtime.result.Text = `{"target":"` + session.WorkspaceID + `/scan"}`
	input := automationMessageInput("帮我运行安全扫描\n  检查 PR  ", "message")
	prepared, err := b.Process(t.Context(), actor, session, input)
	if err != nil || prepared.Operation == nil || runs.calls != 0 || !prepared.Acknowledge {
		t.Fatalf("selection executed before persistence: %#v %v", prepared, err)
	}
	if strings.Contains(runtime.request.UserMessage, "未发布") || strings.Contains(runtime.request.UserMessage, "暂停") || len(runtime.request.AdditionalTools) != 0 || runtime.request.StructuredOutput == nil {
		t.Fatal("selector exposed unavailable flows or execution tools")
	}
	runtime.result.Text = `{"target":"somewhere/else"}`
	runs.flows = nil
	encoded, err := json.Marshal(prepared.Operation)
	if err != nil {
		t.Fatal(err)
	}
	var restored bot.Execution
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	accepted, err := b.AdvanceOperation(t.Context(), actor, session, restored)
	if err != nil || accepted.Execution == nil || runs.calls != 1 || runs.subject != actor.UserID || runs.text != input.Args[0] || runs.key != "message" || runs.revision != 4 {
		t.Fatalf("lost frozen selection: %#v %v", accepted, err)
	}
	if _, err := b.AdvanceOperation(t.Context(), bot.Actor{UserID: "another"}, session, restored); err == nil {
		t.Fatal("another user inherited operation")
	}
	restored.WorkspaceID = "revoked"
	if _, err := b.AdvanceOperation(t.Context(), actor, session, restored); !errors.Is(err, bot.ErrUnauthorized) || runs.calls != 1 {
		t.Fatal("revoked workspace still executed")
	}
}

func TestAutomationLanguageRejectsInvalidOrUnlistedModelTargets(t *testing.T) {
	t.Parallel()
	for _, output := range []string{`{"target":""}`, `{"target":"other/secret"}`, `{"target":"draft"}`, "not JSON"} {
		b, actor, session, runs, runtime := languageAutomationBackend(t)
		runtime.result.Text = output
		result, err := b.Process(t.Context(), actor, session, automationMessageInput("帮我运行流程", "message"))
		if err != nil || result.Operation != nil || result.Execution != nil || runs.calls != 0 || !strings.Contains(result.Text, "流程名称") {
			t.Fatalf("invalid target accepted: %s %#v %v", output, result, err)
		}
	}
}

func TestAutomationRunNameBypassesModelAndOldSubcommandEvents(t *testing.T) {
	t.Parallel()
	b, actor, session, runs, runtime := languageAutomationBackend(t)
	b.AutomationSource = &automationSourceFixture{active: true}
	input, err := bot.Parse("/automation run 安全扫描")
	if err != nil {
		t.Fatal(err)
	}
	input.PlatformBotID, input.IdempotencyKey = "platform-bot-test", "message"
	input.Event = automationMessageInput("", "message").Event
	prepared, err := b.Process(t.Context(), actor, session, input)
	if err != nil || prepared.Operation == nil || prepared.Operation.Kind != automationRunOperation || runtime.called || runs.calls != 0 {
		t.Fatalf("explicit name was intercepted: %#v %v", prepared, err)
	}
	b.AutomationSource = &automationSourceFixture{active: false}
	if _, err := b.AdvanceOperation(t.Context(), actor, session, *prepared.Operation); !errors.Is(err, bot.ErrUnauthorized) || runs.calls != 0 {
		t.Fatal("disabled Bot source still executed")
	}
}

func TestAutomationLanguageRechecksIdentityAfterModelReturns(t *testing.T) {
	t.Parallel()
	b, actor, session, runs, runtime := languageAutomationBackend(t)
	p, err := b.Identity.ResolveActivePrincipal(t.Context(), actor.UserID)
	if err != nil {
		t.Fatal(err)
	}
	password := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	created, err := b.Identity.CreatePlatformAccount(t.Context(), p, "second@example.com", "Second", iam.PlatformRoleAdmin, password)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := b.Identity.ResolveActivePrincipal(t.Context(), created.User.UserID)
	if err != nil {
		t.Fatal(err)
	}
	runtime.run = func(ctx context.Context, _ agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if err := b.Identity.SetUserStatus(ctx, admin, actor.UserID, iam.UserSuspended); err != nil {
			t.Fatal(err)
		}
		return agentruntime.RuntimeResult{Text: `{"target":"` + session.WorkspaceID + `/scan"}`}, nil
	}
	result, err := b.Process(t.Context(), actor, session, automationMessageInput("运行安全扫描", "message"))
	if !errors.Is(err, bot.ErrUnauthorized) || result.Operation != nil || runs.calls != 0 {
		t.Fatal("user suspended during model request still executed", result, err)
	}
}
