package groupchat

import (
	"errors"
	"testing"
)

func TestAcceptedReceiptDoesNotBecomeExternalMessageIdentity(t *testing.T) {
	for _, provider := range []string{"wecom", "dingtalk", "slack"} {
		t.Run(provider, func(t *testing.T) {
			s, _, principal, group := serviceFixture(t)
			ctx := t.Context()
			if err := s.BindChannel(ctx, principal, group.ID, Channel{Provider: provider, InstallationID: "install", ExternalGroupID: "chat"}); err != nil {
				t.Fatal(err)
			}
			send(t, s, principal, group, "one", "已授权的原群结果")
			claimed, err := s.ClaimDelivery(ctx, principal, group.ID, 1)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.CompleteDelivery(ctx, group.ID, 1, claimed.Token); !errors.Is(err, ErrConflict) {
				t.Fatal("completed without provider ACK", err)
			}
			checkpoint := []byte(`{"status":"accepted","receipt":"provider-ack"}`)
			if err = s.SaveDeliveryReceipt(ctx, group.ID, 1, "stale-token", checkpoint, "", "provider-ack"); !errors.Is(err, ErrConflict) {
				t.Fatal("stale sender saved receipt", err)
			}
			if err = s.SaveDeliveryReceipt(ctx, group.ID, 1, claimed.Token, checkpoint, "", "provider-ack"); err != nil {
				t.Fatal(err)
			}
			err = s.CompleteDelivery(ctx, group.ID, 1, claimed.Token)
			if provider == "slack" {
				if !errors.Is(err, ErrConflict) {
					t.Fatal("Slack lost its required real message location", err)
				}
				return
			}
			if err != nil {
				t.Fatal("valid ACK did not complete delivery", err)
			}
			var external, receipt string
			if err = s.db.QueryRow(ctx, `SELECT provider_message_id,delivery_receipt_id FROM fusion_group_outbox WHERE group_id=$1 AND seq=1`, group.ID).Scan(&external, &receipt); err != nil || external != "" || receipt != "provider-ack" {
				t.Fatal("receipt was promoted to external message identity", external, receipt, err)
			}
		})
	}
}
