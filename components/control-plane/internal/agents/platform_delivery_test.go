package agentsservice

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestPlatformDeliveryRechecksFrozenTargetAndIdentities(t *testing.T) {
	target := automation.DeliverTarget{PlatformBotID: "platform-bot-current", ExternalUserID: "ou_me"}
	store := &memoryStore{run: automation.Run{ID: "r", WorkspaceID: "w", CreatedBy: "caller", RunAs: "executor", Status: "succeeded", DeliverTo: &target}}
	revoked := ""
	s := Service{Store: store, Principals: func(ctx context.Context, id string) (iam.Principal, error) {
		p, err := fixturePrincipals(ctx, id)
		if id == revoked {
			p.Memberships, p.WorkspaceIDs = nil, nil
		}
		return p, err
	}, PlatformDelivery: func(_ context.Context, workspace string, got automation.DeliverTarget) error {
		if workspace != "w" || got != target {
			return ErrForbidden
		}
		return nil
	}}
	if err := s.validateDeliverTo(t.Context(), automation.Definition{WorkspaceID: "w", DeliverTo: &target}); err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizePlatformDelivery(t.Context(), "w", "r", 1, target); err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizePlatformDelivery(t.Context(), "w", "r", 2, target); !errors.Is(err, ErrForbidden) {
		t.Fatal("wrong execution generation accepted", err)
	}
	other := target
	other.ExternalUserID = "ou_other"
	if err := s.AuthorizePlatformDelivery(t.Context(), "w", "r", 1, other); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	for _, id := range []string{"caller", "executor"} {
		revoked = id
		if err := s.AuthorizePlatformDelivery(t.Context(), "w", "r", 1, target); !errors.Is(err, ErrForbidden) {
			t.Fatal(id, err)
		}
	}
	revoked = ""
	store.run.Origin = testOrigin("group", "root")
	if err := s.AuthorizePlatformDelivery(t.Context(), "w", "r", 1, target); !errors.Is(err, ErrForbidden) {
		t.Fatal("group result went to private chat", err)
	}
	s.PlatformDelivery = nil
	if admissionCode(s.validateDeliverTo(t.Context(), automation.Definition{DeliverTo: &target})) != CodeDeliverTargetUnavailable {
		t.Fatal("missing platform accepted")
	}
}
