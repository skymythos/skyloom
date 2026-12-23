package application

import (
	"context"
	"errors"
	"net/http"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity/oidcprovider"
	"github.com/jackc/pgx/v5/pgxpool"
)

// buildOIDCProvider 仅在服务入口且部署显式开启时装配；一次性升级不初始化协议状态。
func buildOIDCProvider(pool *pgxpool.Pool, identities *identity.Service, key []byte, skipMigrations bool, ctxArgs ...context.Context) (http.Handler, error) {
	if skipMigrations {
		return nil, nil
	}
	config, enabled, err := oidcprovider.FromEnvironment()
	if err != nil {
		return nil, failStartup(1, "configure OIDC provider", err)
	}
	if !enabled {
		return nil, nil
	}
	if pool == nil || identities == nil {
		return nil, failStartup(1, "build OIDC provider", errors.New("OIDC requires persistent database and identity service"))
	}
	ctx, cancel := context.WithTimeout(defaultContext(firstContext(ctxArgs)), 30*time.Second)
	defer cancel()
	if err = oidcprovider.Migrate(ctx, pool); err != nil {
		return nil, failStartup(1, "migrate OIDC provider", err)
	}
	provider, err := oidcprovider.New(ctx, config, pool, identities, key)
	if err != nil {
		return nil, failStartup(1, "build OIDC provider", err)
	}
	return provider, nil
}
