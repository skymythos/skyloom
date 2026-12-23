package maasintegration

import (
	"context"
	"errors"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/credentialdelivery"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func (s *Service) reconciliationSelection(ctx context.Context) (selection, error) {
	if !s.config.Enabled {
		return selection{}, nil
	}
	selected, err := s.selection(ctx)
	if err != nil {
		return selection{}, err
	}
	if selected.Selected && selected.Binding != s.config.binding() {
		return selection{}, ErrConflict
	}
	return selected, nil
}

func (s *Service) reconcileAdmin(ctx context.Context, revision uint64) error {
	var failures []error
	if err := s.ensureGateway(ctx); err != nil {
		failures = append(failures, s.platformFailure(ctx, revision, "gateway_conflict", err))
	}
	principal, _ := identity.PrincipalFromContext(ctx)
	failures = append(failures, ignoreBusy(s.reconcileAccount(ctx, principal.SubjectID)))
	failures = append(failures, ignoreBusy(s.reconcilePlatform(ctx)))
	return errors.Join(failures...)
}

func ignoreBusy(err error) error {
	if errors.Is(err, errBusy) {
		return nil
	}
	return err
}

func (s *Service) deliverAccountCredential(ctx context.Context, value account) error {
	if err := s.gateways.CheckManagedGateway(ctx, GatewayID, s.config.GatewayURL); err != nil {
		return s.accountFailure(ctx, value, "conflict", "gateway_conflict", err)
	}
	state, code := "failed", "remote_unavailable"
	return credentialdelivery.Run(ctx, ctx, credentialdelivery.Workflow{
		Acquire: func(ctx context.Context) (credentialdelivery.Grant, bool, error) {
			key, err := s.remote.ensureCredential(ctx, value.UserID, false)
			return credentialdelivery.Grant{KeyID: key.KeyID, Secret: key.APIKey, Generation: key.Generation}, true, err
		},
		Deliver: func(ctx context.Context, grant credentialdelivery.Grant) (uint64, error) {
			state, code = "failed", "account_changed"
			principal, err := s.identities.ResolveActivePrincipal(ctx, value.UserID)
			if err != nil {
				return 0, err
			}
			state, code = "conflict", "credential_conflict"
			owned := identity.WithPrincipal(ctx, principal)
			status, err := s.gateways.EnsureManagedCurrent(owned, gateway.SetCredentialRequest{GatewayID: GatewayID, APIKey: grant.Secret, ExpectedRevision: value.CredentialRevision}, s.config.GatewayURL)
			return status.Revision, err
		},
		Record: func(ctx context.Context, result credentialdelivery.Result) error {
			if result.Err != nil {
				return s.accountFailure(ctx, value, state, code, result.Err)
			}
			if result.Receipt == nil {
				return nil
			}
			value.State, value.Error, value.CredentialRevision = "ready", "", result.Receipt.CredentialRevision
			value.RemoteKeyID, value.Generation = result.Receipt.KeyID, result.Receipt.Generation
			return s.store.SaveAccount(ctx, value)
		},
	})
}
