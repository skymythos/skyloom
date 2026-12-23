package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

type larkAuthorizationReporterKey struct{}

// LarkAuthorizationReporter 供受信租约适配器取得本轮恢复事件的持久化入口。
// 身份来自租约与 Turn，不接受 CLI 自选工作区、用户或目标链接。
func LarkAuthorizationReporter(ctx context.Context) func(context.Context, clibroker.AuthorizationRequired) error {
	report, _ := ctx.Value(larkAuthorizationReporterKey{}).(func(context.Context, clibroker.AuthorizationRequired) error)
	return report
}

func withLarkAuthorizationReporter(ctx context.Context, report func(context.Context, clibroker.AuthorizationRequired) error) context.Context {
	return context.WithValue(ctx, larkAuthorizationReporterKey{}, report)
}

func larkAuthorizationEvent(workspaceID string, required clibroker.AuthorizationRequired) (Event, error) {
	if !required.Valid() || required.WorkspaceID != workspaceID {
		return Event{}, ErrInvalid
	}
	data, err := json.Marshal(required)
	return Event{Type: EventType(clibroker.AuthorizationRequiredEventType), Data: data}, err
}

func (tracker *designEventTracker) reportLarkAuthorization(ctx context.Context, required clibroker.AuthorizationRequired) error {
	lease := tracker.currentLease()
	if !required.Valid() || required.WorkspaceID != lease.Turn.WorkspaceID {
		return ErrInvalid
	}
	required = recordPendingConnectorWaitWithStore(ctx, tracker.authWaits, lease.Turn, tracker.conversationType, tracker.agentBotID, tracker.runtimeID, required)
	event, err := larkAuthorizationEvent(lease.Turn.WorkspaceID, required)
	if err != nil {
		return err
	}
	return tracker.appendEvent(ctx, event.Type, event.Data)
}

func (w *Worker) localLarkAuthorizationReporter(turn Turn) func(context.Context, clibroker.AuthorizationRequired) error {
	return func(ctx context.Context, required clibroker.AuthorizationRequired) error {
		if !required.Valid() || required.WorkspaceID != turn.WorkspaceID {
			return ErrInvalid
		}
		required = w.recordPendingConnectorWait(ctx, turn, ConversationTypeAgentSession, "", "", required)
		event, err := larkAuthorizationEvent(turn.WorkspaceID, required)
		if err != nil {
			return err
		}
		recorder, ok := w.config.Repository.(interface {
			AppendLocalEvent(context.Context, string, string, string, string, Event) error
		})
		if !ok {
			return ErrCapabilityUnavailable
		}
		return recorder.AppendLocalEvent(ctx, turn.UserID, turn.WorkspaceID, turn.ConversationID, turn.ID, event)
	}
}

func recordConnectorAuthorizationEvent(ctx context.Context, workspaceID string, required clibroker.AuthorizationRequired, appendEvent func(context.Context, Event) error) {
	if required.WorkspaceID == "" {
		required.WorkspaceID = workspaceID
	}
	if reporter := LarkAuthorizationReporter(ctx); reporter != nil {
		_ = reporter(ctx, required)
		return
	}
	if event, err := larkAuthorizationEvent(workspaceID, required); err == nil && appendEvent != nil {
		_ = appendEvent(ctx, event)
	}
}
