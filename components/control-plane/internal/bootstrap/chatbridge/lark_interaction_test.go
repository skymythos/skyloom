package chatbridge

import (
	"context"
	"errors"
	core "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"testing"
)

func TestInteractionBridgeDoesNotAcknowledgeAbsentOrClosedSession(t *testing.T) {
	t.Parallel()
	bridge := &LarkInteractionBridge{}
	d := core.NotificationDelivery{Target: core.DeliveryTarget{Provider: "lark", TenantID: "tenant"}}
	if receipt, err := bridge.SendNotification(context.Background(), d); !errors.Is(err, core.ErrDeliveryNotSent) || len(receipt) != 0 {
		t.Fatalf("absent session delivered %s %v", receipt, err)
	}
	old := &LarkInteractionSession{provider: "lark", tenant: "tenant"}
	closeOld := bridge.Attach(context.Background(), old, nil)
	current := &LarkInteractionSession{provider: "lark", tenant: "tenant"}
	closeCurrent := bridge.Attach(context.Background(), current, nil)
	closeOld()
	if bridge.sessions["lark\x00tenant"] != current {
		t.Fatal("old close removed new session")
	}
	if _, err := bridge.SendNotification(context.Background(), d); !errors.Is(err, core.ErrDeliveryNotSent) {
		t.Fatal("not ready session accepted", err)
	}
	closeCurrent()
	if len(bridge.sessions) != 0 {
		t.Fatal("closed session retained")
	}
}
func TestInteractionBridgeRejectsGroupAudienceWithoutSummaryContract(t *testing.T) {
	t.Parallel()
	_, err := authorizeInteractionActor(context.Background(), nil, imgateway.CardActionEvent{}, core.DeliveryTarget{DestinationKind: "group_thread"}, "workspace")
	if !errors.Is(err, imgateway.ErrForbidden) {
		t.Fatal("group projected personal evidence", err)
	}
}
