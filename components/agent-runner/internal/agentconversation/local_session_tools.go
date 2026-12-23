package agentconversation

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type localSessionTools struct {
	server           *Server
	store            *Store
	request          native.RunRequest
	authorization    *mcp.ClientSession
	prepareEndpoint  native.MCPServer
	dispatch         *native.ProjectDispatchAuthority
	waitOwner        string
	questionInFlight atomic.Bool
}

func (s *Server) openLocalSessionTools(ctx context.Context, request native.RunRequest) (native.RunRequest, func(), error) {
	grant := request.SessionTools
	if grant == nil {
		return request, func() {}, nil
	}
	if !native.ValidSessionTools(grant) || request.RuntimeGeneration != s.generation || request.MemberID != "" {
		return request, nil, ErrInvalid
	}
	return s.openGrantedLocalSessionTools(ctx, request, grant)
}

func (s *Server) openGrantedLocalSessionTools(ctx context.Context, request native.RunRequest, grant *native.SessionTools) (native.RunRequest, func(), error) {
	prepareEndpoint := grant.Authorization
	prepareEndpoint.Headers = append([]native.HTTPHeader(nil), grant.Authorization.Headers...)
	authorization, err := openSessionAuthorization(ctx, prepareEndpoint)
	if err != nil {
		return request, nil, err
	}
	waitOwner, err := sessionToolID("question-wait-")
	if err != nil {
		_ = authorization.Close()
		return request, nil, err
	}
	dispatch, err := localSessionDispatchAuthority(grant.Dispatch, request)
	if err != nil {
		_ = authorization.Close()
		return request, nil, err
	}
	scope := &localSessionTools{server: s, store: s.store, request: request, authorization: authorization, prepareEndpoint: prepareEndpoint, dispatch: dispatch, waitOwner: waitOwner}
	if err = scope.activateLocalSessionDispatch(ctx); err != nil {
		_ = authorization.Close()
		return request, nil, err
	}
	endpoints, closeServer, err := scope.openEndpoints(ctx, grant.Tools)
	if err != nil {
		_ = authorization.Close()
		return request, nil, err
	}
	var once sync.Once
	closeAll := func() { once.Do(func() { closeServer(); _ = authorization.Close() }) }
	request.MCPServers = append(request.MCPServers, endpoints...)
	request.SessionTools = nil
	return request, closeAll, nil
}

func localSessionDispatchAuthority(grant *native.ProjectDispatchAuthority, request native.RunRequest) (*native.ProjectDispatchAuthority, error) {
	if grant == nil {
		return nil, nil
	}
	authority := *grant
	if authority.WorkspaceID != request.WorkspaceID || authority.ParentConversationID != request.ConversationID {
		return nil, ErrForbidden
	}
	return &authority, nil
}

func (scope *localSessionTools) activateLocalSessionDispatch(ctx context.Context) error {
	if scope.dispatch == nil {
		return nil
	}
	_, err := scope.store.ProjectDispatch(ctx, api.Request{Operation: api.DispatchActivate, WorkspaceID: scope.request.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: *scope.dispatch})})
	return err
}

func (scope *localSessionTools) addTool(server *mcp.Server, name string) {
	description, input, output := sessiontools.PresentationDescription, sessiontools.PresentationInputSchema, sessiontools.PresentationOutputSchema
	if name == sessiontools.SkillReadToolName {
		description, input, output = sessiontools.SkillReadDescription, sessiontools.SkillReadInputSchema, sessiontools.SkillReadOutputSchema
	}
	no := false
	server.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: json.RawMessage(input), OutputSchema: json.RawMessage(output), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &no, OpenWorldHint: &no}}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, ErrInvalid
		}
		sourceID := ""
		if request.Extra != nil {
			sourceID = request.Extra.Header.Get("X-Fusion-MCP-Request-ID")
		}
		out, err := scope.execute(ctx, name, request.Params.Arguments, sourceID)
		if err != nil {
			return sessionToolError()
		}
		var value any
		if json.Unmarshal(out, &value) != nil {
			return nil, ErrInvalid
		}
		return &mcp.CallToolResult{StructuredContent: value, Content: []mcp.Content{&mcp.TextContent{Text: string(out)}}}, nil
	})
}

func sessionToolError() (*mcp.CallToolResult, error) {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "tool_invocation_failed"}}}, nil
}

func serveLocalSessionMCP(ctx context.Context, server *mcp.Server, turnID, name string, tools []string) (native.MCPServer, func(), error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return native.MCPServer{}, nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(secret)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return native.MCPServer{}, nil, err
	}
	handler := sessionToolRequestID(turnID, name, mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, MaxRequestBodyBytes: 2 << 20, PropagateRequestCancellation: true}))
	gate := &sessionToolHandlerGate{}
	httpServer := &http.Server{ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/mcp" || ctx.Err() != nil {
			http.NotFound(w, r)
			return
		}
		if !gate.begin() {
			http.Error(w, "session closed", http.StatusGone)
			return
		}
		defer gate.done()
		handler.ServeHTTP(w, r)
	})}
	done := make(chan struct{})
	go safego.Run("agentconversation.local_session_tools", func() { defer close(done); _ = httpServer.Serve(listener) })
	var once sync.Once
	closeServer := func() { once.Do(func() { gate.stop(); _ = httpServer.Close(); <-done; gate.wait() }) }
	stop := context.AfterFunc(ctx, closeServer)
	closeAll := func() { stop(); closeServer() }
	if ctx.Err() != nil {
		closeAll()
		return native.MCPServer{}, nil, errors.New("session closed")
	}
	return native.MCPServer{Name: name, Type: "http", URL: "http://" + listener.Addr().String() + "/mcp", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer " + token}}, ReadOnlyTools: append([]string(nil), tools...)}, closeAll, nil
}
