package llmproxy

import (
	"context"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

var ErrUnavailable = errors.New("dynamic llm proxy target unavailable")

type GatewayResolver interface {
	ResolveForUser(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error)
}

type DevEnvironmentChecker interface {
	OwnsSandbox(context.Context, string, string) (bool, error)
}

type ResolverConfig struct {
	TokenKey    []byte
	Gateways    GatewayResolver
	DevEnvs     DevEnvironmentChecker
	ResolveTask func(ctx context.Context, claims Claims) (managed.ModelLeaseSpec, error)
}

func NewDynamicResolver(cfg ResolverConfig) func(context.Context, string) (managed.ModelLeaseSpec, error) {
	key := append([]byte(nil), cfg.TokenKey...)
	return func(ctx context.Context, token string) (managed.ModelLeaseSpec, error) {
		claims, err := Verify(key, token)
		if err != nil {
			return managed.ModelLeaseSpec{}, err
		}
		switch claims.Kind {
		case "dev-cli":
			return resolveDevCLI(ctx, cfg, claims)
		case "task":
			return resolveTask(ctx, cfg, claims)
		default:
			return managed.ModelLeaseSpec{}, ErrInvalidToken
		}
	}
}

func resolveDevCLI(ctx context.Context, cfg ResolverConfig, claims Claims) (managed.ModelLeaseSpec, error) {
	if cfg.Gateways == nil || strings.TrimSpace(claims.UserID) == "" || strings.TrimSpace(claims.GatewayID) == "" {
		return managed.ModelLeaseSpec{}, ErrUnavailable
	}
	if cfg.DevEnvs != nil {
		owned, err := cfg.DevEnvs.OwnsSandbox(ctx, claims.UserID, claims.SandboxID)
		if err != nil || !owned {
			return managed.ModelLeaseSpec{}, ErrUnavailable
		}
	}
	resolved, err := cfg.Gateways.ResolveForUser(ctx, claims.UserID, llmgateway.ModelRef{
		GatewayID: claims.GatewayID,
		Model:     claims.Model,
	})
	if err != nil {
		return managed.ModelLeaseSpec{}, err
	}
	return buildLeaseSpec("dev-cli:"+claims.SandboxID, claims.Protocol, resolved), nil
}

func resolveTask(ctx context.Context, cfg ResolverConfig, claims Claims) (managed.ModelLeaseSpec, error) {
	if cfg.ResolveTask == nil {
		return managed.ModelLeaseSpec{}, ErrUnavailable
	}
	return cfg.ResolveTask(ctx, claims)
}

func buildLeaseSpec(runKey, requestedProtocol string, resolved llmgateway.ResolvedModel) managed.ModelLeaseSpec {
	base := resolved.RawBaseURL
	if base == "" {
		base = resolved.BaseURL
	}
	protocol := strings.TrimSpace(requestedProtocol)
	if protocol == "" {
		protocol = string(resolved.Protocol)
	}
	return managed.ModelLeaseSpec{
		RunKey:   runKey,
		Protocol: protocol,
		BaseURL:  base,
		APIKey:   resolved.Secret,
	}
}
