package botchannel

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type automationFeedbackSender struct {
	engineSender
	feedback []Reply
}

func (s *automationFeedbackSender) Acknowledge(_ context.Context, r Reply) error {
	s.feedback = append(s.feedback, r)
	return nil
}

func TestAutomationUsesProcessingReactionAndSeparateFinalReply(t *testing.T) {
	store, backend, _ := newEngineFakes()
	sender := &automationFeedbackSender{}
	engine := &Engine{store: store, backend: backend, sender: sender}
	job := testJob("command", "/automation check input")
	session := Session{Provider: "lark", TenantID: "tenant", ChatID: "chat", ScopeID: job.Event.MessageID, UserID: "user"}
	request := &AutomationRunRequest{Revision: 1, Inputs: map[string]any{"request": "input"}}
	backend.result = Result{Session: session, Acknowledge: true, Operation: &Execution{Kind: "automation-run", AutomationRun: request}}
	if err := engine.processInput(t.Context(), *job, backend.actor, session, Input{Command: "automation"}); err != nil {
		t.Fatal(err)
	}
	if len(sender.feedback) != 1 || !sender.feedback[0].Streaming || sender.feedback[0].ReplyTo != job.Event.MessageID || len(store.finished) != 1 || store.finished[0].reply != nil {
		t.Fatal("processing must use only original-message reaction")
	}

	job.Snapshot, job.Execution = &session, &Execution{Kind: "agents-run"}
	backend.pollResult = PollResult{Done: true, Text: "ACK"}
	if err := engine.poll(t.Context(), backend.actor, *job); err != nil {
		t.Fatal(err)
	}
	final := store.finished[len(store.finished)-1].reply
	if final == nil || final.Text != "ACK" || final.Streaming || !final.PlainText {
		t.Fatal("final result must be a separate plain-text reply", final)
	}
}

func TestAutomationNaturalMessageDoesNotPublishAssistantPlaceholder(t *testing.T) {
	store, backend, _ := newEngineFakes()
	sender := &automationFeedbackSender{}
	engine := &Engine{store: store, backend: backend, sender: sender}
	job := testJob("natural", "帮我运行安全扫描")
	session := Session{UserID: "user", Mode: "assistant"}
	backend.result = Result{Session: session, Acknowledge: true, Operation: &Execution{Kind: "automation-run"}}
	input := Input{Text: job.Event.Text, PlatformBotID: "platform-bot-test"}
	if err := engine.processInput(t.Context(), *job, backend.actor, session, input); err != nil {
		t.Fatal(err)
	}
	if len(store.progress) != 0 || len(sender.feedback) != 1 || len(store.finished) != 1 || store.finished[0].reply != nil {
		t.Fatal("natural workflow start emitted an assistant placeholder or acceptance message")
	}
}

func TestAutomationPreservesBodyAndRejectsMissingInput(t *testing.T) {
	for _, prefix := range []string{"/automation ", "/automation\t", "/Automation "} {
		body := "检查 PR\n  保留缩进、\"引号\" 和 \\ 路径  "
		input, err := Parse(prefix + "review " + body)
		if err != nil || input.Command != "automation" || len(input.Args) != 1 || input.Args[0] != "review" || input.Text != body || !KnownCommand(input.Command) {
			t.Fatalf("input=%#v err=%v", input, err)
		}
	}
	for _, text := range []string{"/automation", "/automation \n ", "/automation run", "/automation run \n "} {
		if _, err := Parse(text); err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
	for _, text := range []string{"引用 /automation review body", "```\n/automation review body\n```"} {
		input, err := Parse(text)
		if err != nil || input.Command != "" {
			t.Fatalf("quoted command parsed: %#v %v", input, err)
		}
	}
}

func TestAutomationRequestSurvivesPersistentJobReload(t *testing.T) {
	ctx, store := postgresTestStore(t)
	event := testEvent("automation", "chat", "sender")
	event.PlatformBotID = "platform-bot-app"
	if err := store.Enqueue(ctx, event); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "worker", time.Now().Add(time.Second), time.Minute)
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	op := &Execution{Kind: "automation-run", ID: "stable-event", WorkspaceID: "original-workspace", Operation: true, StartedAt: time.Now().UTC(), AutomationRun: &AutomationRunRequest{ConnectorID: event.PlatformBotID, Revision: 2, Inputs: map[string]any{"request": "PR\n  完整内容"}, Origin: &automation.MessageOrigin{Provider: event.Provider, MessageID: event.MessageID}}}
	session := Session{Provider: event.Provider, TenantID: event.TenantID, ChatID: event.ChatID, ScopeID: job.ReplyTo, UserID: "sender", WorkspaceID: op.WorkspaceID}
	followup := &Job{ID: "automation-operation", Event: event, Snapshot: &session, Execution: op, ReplyTo: job.ReplyTo, Threaded: job.Threaded}
	if err := store.FinishJob(ctx, *job, &session, nil, nil, followup); err != nil {
		t.Fatal(err)
	}
	reloaded, err := store.ClaimJob(ctx, event.Provider, event.TenantID, "restarted-worker", time.Now().Add(time.Minute), time.Minute)
	if err != nil || reloaded == nil || !reflect.DeepEqual(reloaded.Execution, op) || reloaded.Event.PlatformBotID != event.PlatformBotID || reloaded.ReplyTo != job.ReplyTo {
		t.Fatalf("%#v %v", reloaded, err)
	}
}

type deniedAutomationPoll struct{ *engineBackend }

func (deniedAutomationPoll) Poll(context.Context, Actor, Session, Execution) (PollResult, error) {
	return PollResult{}, errors.Join(ErrUnauthorized, errors.New("platform application changed"))
}

func TestAutomationRevocationEndsPollWithoutReplyOrRetry(t *testing.T) {
	store, backend, _ := newEngineFakes()
	engine := &Engine{store: store, backend: deniedAutomationPoll{backend}}
	job := Job{ID: "poll", Snapshot: &Session{UserID: "sender"}, Execution: &Execution{Kind: "agents-run"}}
	if err := engine.poll(t.Context(), Actor{UserID: "sender"}, job); err != nil {
		t.Fatal(err)
	}
	if len(store.finished) != 1 || store.finished[0].reply != nil || store.finished[0].followup != nil || len(store.retriedJobs) != 0 {
		t.Fatalf("revoked poll still active: %#v", store.finished)
	}
}
