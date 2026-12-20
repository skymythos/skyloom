package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
)

type interactionPolicyIdentity struct {
	enabled bool
	err     error
}

func (i *interactionPolicyIdentity) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return identity.Principal{SubjectID: "user"}, i.err
}
func (i *interactionPolicyIdentity) GetAccountProfile(context.Context, identity.Principal) (identity.AccountProfile, error) {
	return identity.AccountProfile{ApprovalNotifications: i.enabled}, i.err
}

type interactionPolicyItems struct{ err error }

func (i *interactionPolicyItems) GetItem(context.Context, interaction.Scope, string) (interaction.Item, error) {
	return interaction.Item{}, i.err
}
func TestInteractionNotificationsUseWebAndRecheckCurrentEligibility(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	identities := &interactionPolicyIdentity{enabled: true}
	items := &interactionPolicyItems{}
	var accessErr error
	p := interactionNotificationPolicy{identity: identities, items: items, authorize: func(context.Context, interaction.Scope) error { return accessErr }}
	event := interaction.NotificationEvent{RecipientUserID: "user", WorkspaceID: "ws", ItemID: "item"}
	targets, err := p.Targets(ctx, event)
	if err != nil || len(targets) != 1 || targets[0].Channel != "web" || targets[0].UserID != "user" {
		t.Fatalf("targets=%+v err=%v", targets, err)
	}
	d := interaction.NotificationDelivery{Event: event, Target: targets[0]}
	accessErr = interaction.ErrForbidden
	if err = p.AuthorizeDelivery(ctx, d); !errors.Is(err, interaction.ErrForbidden) {
		t.Fatal("revocation ignored", err)
	}
	targets, err = p.Targets(ctx, event)
	if err != nil || len(targets) != 0 {
		t.Fatal("revoked recipient planned", err)
	}
	accessErr = nil
	identities.enabled = false
	if err = p.AuthorizeDelivery(ctx, d); !errors.Is(err, interaction.ErrForbidden) {
		t.Fatal("preference ignored", err)
	}
	identities.enabled = true
	identities.err = errors.New("store offline")
	if _, err = p.Targets(ctx, event); !errors.Is(err, interaction.ErrUnavailable) {
		t.Fatal("profile failure became success", err)
	}
	identities.err = nil
	items.err = interaction.ErrNotFound
	if targets, err = p.Targets(ctx, event); err != nil || len(targets) != 0 {
		t.Fatal("deleted item planned", err)
	}
	items.err = nil
	d.Target.UserID = "another"
	if err = p.AuthorizeDelivery(ctx, d); !errors.Is(err, interaction.ErrForbidden) {
		t.Fatal("recipient changed", err)
	}
}
