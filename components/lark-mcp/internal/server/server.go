package server

import (
	"context"
	"crypto/hmac"
	"fmt"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/executor"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/skills"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Server struct {
	gatewayToken string
	registry     *catalog.Registry
	skills       *skills.Catalog
	executor     *executor.Executor
	mux          *http.ServeMux
}

func New(gatewayToken string, registry *catalog.Registry, skillCatalog *skills.Catalog, exec *executor.Executor) (*Server, error) {
	if len(gatewayToken) < 32 {
		return nil, fmt.Errorf("gateway management token must be at least 32 characters")
	}
	s := &Server{
		gatewayToken: gatewayToken,
		registry:     registry,
		skills:       skillCatalog,
		executor:     exec,
		mux:          http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	s.mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready"))
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		callCtx, err := decodeCallContextHeader(r.Header.Get(mcpgatewayv1.LarkContextHeader))
		if err != nil {
			return s.emptyServer()
		}
		return s.buildMCPServer(callCtx)
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	s.mux.Handle("/mcp", s.requireAuth(mcpHandler))
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.gatewayToken)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if _, err := decodeCallContextHeader(r.Header.Get(mcpgatewayv1.LarkContextHeader)); err != nil {
			http.Error(w, "invalid lark context header", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) emptyServer() *mcp.Server {
	return mcp.NewServer(&mcp.Implementation{Name: "fusion-lark-mcp", Version: "1.0.98"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
}

func (s *Server) buildMCPServer(callCtx runtimeext.CallContext) *mcp.Server {
	caps := &mcp.ServerCapabilities{
		Tools:     &mcp.ToolCapabilities{},
		Resources: &mcp.ResourceCapabilities{},
	}
	caps.AddExtension(mcpskills.ExtensionID, extSettings{
		"allowScripts": false,
		"skills":       s.skills.Manifests(),
	})
	srv := mcp.NewServer(&mcp.Implementation{Name: "fusion-lark-mcp", Version: "1.0.98"}, &mcp.ServerOptions{
		Capabilities: caps,
	})
	tools := s.registry.ListTools(callCtx)
	for _, tool := range tools {
		t := tool
		srv.AddTool(t, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return s.executor.Call(ctx, callCtx, t.Name, req.Params.Arguments), nil
		})
	}
	for _, manifest := range s.skills.Manifests() {
		for _, res := range manifest.Resources {
			desc := res
			srv.AddResource(&mcp.Resource{
				URI:         desc.URI,
				Name:        manifest.Name + "/" + desc.Path,
				Title:       manifest.Name,
				Description: manifest.Description,
				MIMEType:    desc.MediaType,
				Size:        desc.Size,
			}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				content, mimeType, ok := s.skills.ReadURI(req.Params.URI)
				if !ok {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
				return &mcp.ReadResourceResult{
					Contents: []*mcp.ResourceContents{{
						URI:      req.Params.URI,
						MIMEType: mimeType,
						Text:     string(content),
					}},
				}, nil
			})
		}
	}
	return srv
}

type extVal = any
type extSettings = map[string]extVal

type ContextHeaderPayload = mcpgatewayv1.LarkContextPayload

func EncodeCallContextHeader(payload ContextHeaderPayload) (string, error) {
	return mcpgatewayv1.EncodeLarkContextHeader(payload)
}

func decodeCallContextHeader(header string) (runtimeext.CallContext, error) {
	payload, err := mcpgatewayv1.DecodeLarkContextHeader(header)
	if err != nil {
		return runtimeext.CallContext{}, err
	}
	return runtimeext.CallContext{
		Mode:                  payload.Mode,
		IdentityMode:          payload.IdentityMode,
		Provider:              payload.Provider,
		AppID:                 payload.AppID,
		AppUserScopes:         payload.AppUserScopes,
		AppTenantScopes:       payload.AppTenantScopes,
		AppScopesIntrospected: payload.AppScopesIntrospected,
		WorkspaceID:           payload.WorkspaceID,
		OwnerUserID:           payload.OwnerUserID,
		Shared:                payload.Shared,
		GroupChatID:           payload.GroupChatID,
		BoundExternalChatID:   payload.BoundExternalChatID,
		ExternalTenantID:      payload.ExternalTenantID,
		SelectedConnectionID:  payload.SelectedConnectionID,
		UserAccessToken:       payload.UserAccessToken,
		TenantAccessToken:     payload.TenantAccessToken,
		GrantedScopes:         payload.GrantedScopes,
		Connections:           payload.Connections,
		AllowedTools:          payload.AllowedTools,
		DeniedTools:           payload.DeniedTools,
		HasAllowedToolsFilter: payload.HasAllowedToolsFilter,
		AuthorizationGuidance: payload.AuthorizationGuidance,
		FileBridgeURL:         payload.FileBridgeURL,
		FileBridgeToken:       payload.FileBridgeToken,
		AuthRequiredReason:    payload.AuthRequiredReason,
		MissingScopes:         payload.MissingScopes,
		Caller:                payload.Caller,
	}, nil
}
