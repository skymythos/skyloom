package application

import (
	"context"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/browserpreview"
	"net/http"
)

func registerBrowserPreview(life *lifecycle, mux *http.ServeMux, f foundation, x *execution, c collabLayer) error {
	config := browserpreview.Config{
		ResolveConsoleOrigin: f.stores.webhookConfig.ConsolePublicBaseURL,
		RevalidateRequest:    f.identity.session.AuthenticateRequest,
		ResolveRuntime: func(ctx context.Context, p identity.Principal, id string) (browserpreview.Runtime, error) {
			base, generation, err := x.developmentEnvironmentService.BrowserPreviewEndpoint(ctx, p, id)
			return browserpreview.Runtime{BaseURL: base, Generation: generation, BearerToken: x.developmentEnvironmentService.DaemonBearerToken(ctx, p, generation)}, err
		},
		AuthorizeFile: func(ctx context.Context, p identity.Principal, workspace, conversation string) error {
			detail, err := c.workspace.application.GetConversation(ctx, p, workspace, conversation)
			if err != nil {
				return err
			}
			if detail.Conversation.Type != workspaceagent.ConversationTypeAgentSession {
				return workspaceagent.ErrForbidden
			}
			return f.identity.service.CanUseWorkspaceOrganization(ctx, workspace)
		},
	}
	service, err := browserpreview.New(config)
	if err != nil {
		return failStartup(2, "configure browser preview", err)
	}
	life.OnStop(service.Close)
	mux.Handle(browserpreview.Prefix, f.identity.authenticator.Middleware(service))
	return nil
}
