package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type guardedSpeakerBackend struct {
	botchannel.Backend
	actor                     botchannel.Actor
	resolveErr, permissionErr error
}

func (b guardedSpeakerBackend) Resolve(context.Context, botchannel.Event) (botchannel.Actor, error) {
	return b.actor, b.resolveErr
}
func (b guardedSpeakerBackend) CanDeliver(context.Context, botchannel.Actor, botchannel.Session) error {
	return b.permissionErr
}

type guardedSpeakerSender struct{ calls int }

func (s *guardedSpeakerSender) SendBotReply(context.Context, imgateway.Reply) error {
	s.calls++
	return nil
}

func TestManagedPlatformGuardDeliversGroupRepliesByCurrentSpeakerPermission(t *testing.T) {
	t.Parallel()
	outage := errors.New("IAM unavailable")
	for _, test := range []struct {
		name      string
		backend   guardedSpeakerBackend
		generic   bool
		wantSends int
		wantErr   error
	}{
		{name: "owner", backend: guardedSpeakerBackend{actor: botchannel.Actor{UserID: "owner"}}, wantSends: 1},
		{name: "rebound identity", backend: guardedSpeakerBackend{actor: botchannel.Actor{UserID: "other"}}},
		{name: "revoked", backend: guardedSpeakerBackend{actor: botchannel.Actor{UserID: "owner"}, permissionErr: botchannel.ErrUnauthorized}},
		{name: "unlinked", backend: guardedSpeakerBackend{resolveErr: botchannel.ErrUnauthorized}},
		{name: "outage", backend: guardedSpeakerBackend{resolveErr: outage}, wantErr: outage},
		{name: "generic help", generic: true, wantSends: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			sender := &guardedSpeakerSender{}
			guard := larkPlatformGuard{Backend: test.backend, sender: sender}
			reply := botchannel.Reply{Event: botchannel.Event{Group: true, SenderID: "external-owner"}, Session: &botchannel.Session{Group: true, UserID: "owner"}, Text: "result"}
			if test.generic {
				reply.Session = nil
			}
			err := guard.SendBotReply(t.Context(), reply)
			if !errors.Is(err, test.wantErr) || sender.calls != test.wantSends {
				t.Fatalf("send=%d err=%v", sender.calls, err)
			}
		})
	}
}

type guardedConversationBackend struct {
	botchannel.Backend
	projected bool
	processed bool
}

func (b *guardedConversationBackend) ProjectConversation(_ context.Context, a botchannel.Actor, s botchannel.Session, e *botchannel.Execution) (botchannel.ConversationViews, error) {
	b.projected = a.UserID == "owner" && s.ConversationID == "conversation" && e.ID == "turn"
	return botchannel.ConversationViews{Control: &imgateway.SessionControlView{Mode: "fusion-bot"}}, nil
}
func (b *guardedConversationBackend) ProcessControl(_ context.Context, a botchannel.Actor, s botchannel.Session, in botchannel.ControlInput) (botchannel.Result, error) {
	b.processed = a.UserID == "owner" && s.ConversationID == "conversation" && in.Action == "control_model" && in.IdempotencyKey == "durable"
	return botchannel.Result{Session: s, Text: "已选择"}, nil
}
func TestManagedPlatformGuardPreservesConversationCapabilities(t *testing.T) {
	t.Parallel()
	backend := &guardedConversationBackend{}
	// 与 lark_managed.go 相同：Engine 的依赖静态类型只有旧 Backend。
	var wired botchannel.Backend = larkPlatformGuard{Backend: backend}
	conversation, ok := wired.(botchannel.ConversationBackend)
	if !ok {
		t.Fatal("production guard erased conversation capabilities")
	}
	actor, session := botchannel.Actor{UserID: "owner"}, botchannel.Session{ConversationID: "conversation"}
	if _, err := conversation.ProjectConversation(t.Context(), actor, session, &botchannel.Execution{ID: "turn"}); err != nil {
		t.Fatal(err)
	}
	if _, err := conversation.ProcessControl(t.Context(), actor, session, botchannel.ControlInput{Action: "control_model", IdempotencyKey: "durable"}); err != nil {
		t.Fatal(err)
	}
	if !backend.projected || !backend.processed {
		t.Fatal("guard did not preserve authorized arguments")
	}
}

type guardedOperationBackend struct {
	botchannel.Backend
	advanced  bool
	abandoned bool
	expired   bool
}

func (b *guardedOperationBackend) AdvanceOperation(_ context.Context, a botchannel.Actor, s botchannel.Session, op botchannel.Execution) (botchannel.Result, error) {
	b.advanced = a.UserID == "owner" && op.Kind == larkDraftCreateOperation && op.ID == "draft"
	return botchannel.Result{Session: s}, nil
}
func (b *guardedOperationBackend) AbandonOperation(s botchannel.Session, op botchannel.Execution) botchannel.Result {
	b.abandoned = op.ID == "draft"
	return botchannel.Result{Session: s}
}
func (b *guardedOperationBackend) ExpireOperation(s botchannel.Session, op botchannel.Execution) (botchannel.Result, bool) {
	b.expired = op.ID == "draft"
	return botchannel.Result{Session: s}, true
}

func TestManagedPlatformGuardPreservesOperationCapabilities(t *testing.T) {
	t.Parallel()
	backend := &guardedOperationBackend{}
	var wired botchannel.Backend = larkPlatformGuard{Backend: backend}
	operations, ok := wired.(botchannel.OperationBackend)
	if !ok {
		t.Fatal("production guard erased operation capabilities")
	}
	operation := botchannel.Execution{Kind: larkDraftCreateOperation, ID: "draft", Operation: true}
	if _, err := operations.AdvanceOperation(t.Context(), botchannel.Actor{UserID: "owner"}, botchannel.Session{}, operation); err != nil {
		t.Fatal(err)
	}
	operations.AbandonOperation(botchannel.Session{}, operation)
	if _, ok := operations.ExpireOperation(botchannel.Session{}, operation); !ok || !backend.advanced || !backend.abandoned || !backend.expired {
		t.Fatal("guard did not forward operation arguments")
	}
	bare := larkPlatformGuard{Backend: &guardedConversationBackend{}}
	if _, err := bare.AdvanceOperation(t.Context(), botchannel.Actor{UserID: "owner"}, botchannel.Session{}, operation); err == nil {
		t.Fatal("missing operation backend must stay retryable instead of dropping the operation")
	}
	if _, ok := bare.ExpireOperation(botchannel.Session{}, operation); ok {
		t.Fatal("missing operation backend must not expire operations")
	}
}
