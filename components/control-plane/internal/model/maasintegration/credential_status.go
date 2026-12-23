package maasintegration

import (
	"context"
	"errors"

	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func (s *Service) deploymentAvailable(ctx context.Context) bool {
	return s.remote.capabilities(ctx) == nil
}

func (s *Service) selectGateway(ctx context.Context, expected uint64) error {
	if _, err := s.store.Select(ctx, s.config.binding(), expected); err != nil {
		return err
	}
	if err := s.ensureGateway(ctx); err != nil {
		return s.store.SavePlatform(ctx, false, 0, "gateway_conflict")
	}
	return nil
}

func (s *Service) platformCredentialCurrent(ctx context.Context, revision uint64) bool {
	values, err := s.gateways.StatusPlatform(ctx, GatewayID)
	return err == nil && len(values) == 1 && values[0].Configured && values[0].Revision == revision
}

func (s *Service) personalCredentialCurrent(ctx context.Context, revision uint64) bool {
	values, err := s.gateways.StatusCurrent(ctx, GatewayID)
	return err == nil && len(values) == 1 && values[0].Configured && values[0].Revision == revision
}

func (s *Service) requireNewGateway(ctx context.Context) error {
	_, err := s.gateways.GetAdmin(ctx, GatewayID)
	if errors.Is(err, gateway.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrConflict
}
