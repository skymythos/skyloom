package application

import (
	"context"
	"net/http"
	"os"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// identityModule 是身份域的装配结果：会话身份服务、认证器和首次安装入口。
type identityModule struct {
	service       *identity.Service
	session       *identity.SessionAuthenticator
	authenticator controlPlaneAuthenticator
	setupHandler  http.Handler
	authMode      string
}

// buildIdentity 创建身份服务与会话认证器，并写入默认的公共 Git 站点。
func buildIdentity(repository *identity.PostgresRepository, gitRegistry *gitconnector.Registry, ctxArgs ...context.Context) (identityModule, error) {
	service := identity.NewService(repository)
	sessionAuthenticator := identity.NewSessionAuthenticator(service)
	module := identityModule{
		service:       service,
		session:       sessionAuthenticator,
		authenticator: sessionAuthenticator,
		setupHandler:  sessionAuthenticator.SetupHandler(os.Getenv("FUSION_SETUP_TOKEN")),
		authMode:      "postgres_session",
	}
	if err := gitRegistry.BootstrapDefaults(defaultContext(firstContext(ctxArgs))); err != nil {
		return identityModule{}, failStartup(1, "bootstrap Git connector", err)
	}
	return module, nil
}
