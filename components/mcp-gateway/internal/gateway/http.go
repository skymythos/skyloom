package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Handler 的 /v1 仅接受控制面凭据，/mcp/{id} 与 /sse/{id} 使用绑定专用的短期凭据。
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	legacy := newSSEGateway(s)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("/mcp/{id}", s.serveMCP)
	mux.HandleFunc("/sse/{id}", legacy.open)
	mux.HandleFunc("/sse/{id}/{session}", legacy.message)
	mux.Handle("POST /v1/bindings", s.management(handleJSON(s.Prepare)))
	mux.Handle("POST /v1/discover", s.management(handleJSON(s.Discover)))
	mux.Handle("POST /v1/preview", s.management(handleJSON(s.Preview)))
	mux.Handle("POST /v1/openapi-tools", s.management(handleJSON(s.OpenAPITools)))
	mux.Handle("POST /v1/tool-catalog", s.management(handleJSON(s.ToolCatalog)))
	mux.Handle("POST /v1/tool-policy", s.management(handleJSON(s.SaveToolPolicy)))
	mux.Handle("POST /v1/call", s.management(handleJSON(s.callBinding)))
	mux.Handle("POST /v1/oauth/begin", s.management(handleJSON(s.beginOAuth)))
	mux.Handle("POST /v1/oauth/complete", s.management(handleJSON(s.oauth.Finish)))
	mux.Handle("POST /v1/oauth/revoke", s.management(handleJSON(s.revokeOAuth)))
	mux.Handle("POST /v1/policy", s.management(handleJSON(s.policy)))
	return mux
}

func (s *Service) ready(w http.ResponseWriter, r *http.Request) {
	_, err := s.config.Store.Get(r.Context(), "health:probe")
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		writeFault(w, ErrUpstream)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Service) management(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.managementOK(r) {
			writeFault(w, ErrForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func handleJSON[In, Out any](call func(context.Context, In) (Out, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input In
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
		d.DisallowUnknownFields()
		if d.Decode(&input) != nil || !atEOF(d) {
			writeFault(w, ErrInvalid)
			return
		}
		output, err := call(r.Context(), input)
		if err != nil {
			writeFault(w, err)
			return
		}
		writeJSON(w, http.StatusOK, output)
	})
}

func atEOF(d *json.Decoder) bool { var extra any; return errors.Is(d.Decode(&extra), io.EOF) }
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeFault(w http.ResponseWriter, err error) {
	if diagnostic, ok := errors.AsType[*upstreamDiagnostic](err); ok {
		writeJSON(w, http.StatusBadGateway, api.Fault{Code: diagnostic.code, Info: diagnostic.code, UpstreamStatus: diagnostic.status, RPCCode: diagnostic.rpcCode})
		return
	}
	status, code := http.StatusBadGateway, "upstream_unavailable"
	switch {
	case errors.Is(err, ErrInvalid), errors.Is(err, oauth.ErrInvalidState):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, ErrAuthorization), errors.Is(err, oauth.ErrAuthorizationRequired), errors.Is(err, oauth.ErrRevoked):
		status, code = http.StatusUnauthorized, "authorization_required"
	case errors.Is(err, storage.ErrConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, storage.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	}
	writeJSON(w, status, api.Fault{Code: code, Info: code})
}

func (s *Service) serveMCP(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	scopedTools, ok := s.verifyLease(id, r.Header.Get("Authorization"))
	if !ok {
		writeFault(w, ErrForbidden)
		return
	}
	server, err := s.mcpServerScoped(r.Context(), id, scopedTools)
	if err != nil {
		writeFault(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}).ServeHTTP(w, r)
}

func toolFailure(err error) (*mcp.CallToolResult, error) {
	text := "upstream unavailable; execution outcome may be unknown"
	if errors.Is(err, ErrForbidden) {
		text = "tool is disabled or forbidden"
	}
	if errors.Is(err, ErrAuthorization) {
		text = "upstream authorization required"
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
}

func (s *Service) beginOAuth(ctx context.Context, q api.OAuthBeginRequest) (api.OAuthBegin, error) {
	c, _, err := s.load(ctx, q.ConnectionID)
	if err != nil {
		return api.OAuthBegin{}, err
	}
	if !c.Enabled || c.Binding.Source.Auth.Type != "oauth" {
		return api.OAuthBegin{}, ErrInvalid
	}
	sharedID, err := s.oauth.BindingID(ctx, q.ConnectionID, c.Binding)
	if err != nil {
		return api.OAuthBegin{}, err
	}
	return s.oauth.Begin(ctx, sharedID, c.Binding.Source, q.CallbackURL, q.ReturnTo)
}

func (s *Service) revokeOAuth(ctx context.Context, q api.ConnectionRequest) (map[string]bool, error) {
	c, _, err := s.load(ctx, q.ConnectionID)
	if err != nil {
		return nil, err
	}
	if c.Binding.Source.Auth.Type != "oauth" {
		return nil, ErrInvalid
	}
	sharedID, err := s.oauth.BindingID(ctx, q.ConnectionID, c.Binding)
	if err != nil {
		return nil, err
	}
	err = s.oauth.Revoke(ctx, sharedID)
	return map[string]bool{"revoked": err == nil}, err
}

func (s *Service) policy(ctx context.Context, q api.PolicyRequest) (map[string]bool, error) {
	if q.ConnectionID == "" || len(q.AllowedTools) > 1000 {
		return nil, ErrInvalid
	}
	err := s.update(ctx, q.ConnectionID, func(c *connection) error { c.Enabled = q.Enabled; c.AllowedTools = q.AllowedTools; return nil }, false)
	return map[string]bool{"updated": err == nil}, err
}

func (s *Service) callBinding(ctx context.Context, q api.CallRequest) (*mcp.CallToolResult, error) {
	if strings.TrimSpace(q.Name) == "" || !json.Valid(q.Arguments) {
		return nil, ErrInvalid
	}
	scoped := bindingLeaseScope(q.Binding)
	p, err := s.Prepare(ctx, q.Binding)
	if err != nil {
		return nil, err
	}
	return s.callScoped(ctx, p.ConnectionID, q.Name, q.Arguments, scoped)
}
