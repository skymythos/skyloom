package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"github.com/coder/websocket"
)

const terminalSubprotocol = "fusion.terminal.v1"

func (h *Handler) proxyWebSocket(writer http.ResponseWriter, request *http.Request, grant *sandboxaccessv1.SandboxAccessGrant, app sandboxaccessv1.SandboxApp, route Route) {
	target := *route.Upstream
	requestPath := request.URL.Path
	target.Path = joinPath(route.Upstream.Path, requestPath)
	target.RawQuery = request.URL.RawQuery
	if target.Scheme == "https" {
		target.Scheme = "wss"
	} else {
		target.Scheme = "ws"
	}
	headers := http.Header{}
	if route.UpstreamBearer != "" {
		headers.Set("Authorization", "Bearer "+route.UpstreamBearer)
	}
	headers.Set("X-Forwarded-User", grant.GetSubjectId())
	headers.Set("X-Fusion-Public-Host", request.Host)
	headers.Set("X-Fusion-Grant-ID", grant.GetGrantId())
	headers.Set("X-Fusion-Runtime-Generation", fmt.Sprint(grant.GetRuntimeGeneration()))
	headers.Set("X-Fusion-Grant-Expires-At", fmt.Sprint(grant.GetExpiresAtUnixMillis()))
	headers.Set("X-Fusion-Terminal-Target", grant.GetTarget())
	subprotocols := requestedWebSocketSubprotocols(request.Header)
	terminalApp := app == sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL || app == sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL
	if terminalApp && (len(subprotocols) != 1 || subprotocols[0] != terminalSubprotocol) {
		http.Error(writer, "native terminal subprotocol required", http.StatusBadRequest)
		return
	}
	upstream, _, err := websocket.Dial(request.Context(), target.String(), &websocket.DialOptions{HTTPHeader: headers, Subprotocols: subprotocols})
	if err != nil {
		http.Error(writer, "Sandbox application unavailable", http.StatusBadGateway)
		return
	}
	// This is a transparent application tunnel. VS Code's remote protocol
	// routinely sends extension manifests and workbench state larger than the
	// library's 32 KiB default, so imposing that default here causes a silent
	// 1009/1006 reconnect loop before the official extension can activate.
	if terminalApp {
		upstream.SetReadLimit(128 << 10)
	} else {
		upstream.SetReadLimit(-1)
	}
	defer upstream.CloseNow()
	originPatterns := []string{request.Host}
	for _, origin := range h.trustedOrigins {
		if parsed, parseErr := url.Parse(origin); parseErr == nil {
			originPatterns = append(originPatterns, parsed.Host)
		}
	}
	acceptOptions := &websocket.AcceptOptions{OriginPatterns: originPatterns}
	if negotiated := upstream.Subprotocol(); negotiated != "" {
		acceptOptions.Subprotocols = []string{negotiated}
	}
	client, err := websocket.Accept(writer, request, acceptOptions)
	if err != nil {
		return
	}
	if terminalApp {
		client.SetReadLimit(128 << 10)
	} else {
		client.SetReadLimit(-1)
	}
	defer client.CloseNow()

	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	done := make(chan struct{}, 2)
	go copyWebSocket(ctx, client, upstream, done)
	go copyWebSocket(ctx, upstream, client, done)
	ticker := time.NewTicker(h.fenceInterval)
	defer ticker.Stop()
	cookie, _ := request.Cookie(sessionCookie) // authorize already required this cookie.
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			session, active := h.currentSession(cookie.Value)
			if !active || session.App != app || !sameSessionScope(grant, session.Grant) {
				_ = client.Close(websocket.StatusPolicyViolation, "Sandbox access grant expired")
				_ = upstream.Close(websocket.StatusGoingAway, "Sandbox access grant expired")
				return
			}
			current, resolveErr := h.resolver.Resolve(ctx, session.Grant, app)
			if resolveErr != nil || current.RuntimeGeneration != grant.GetRuntimeGeneration() || !sameUpstream(current.Upstream, route.Upstream) {
				_ = client.Close(websocket.StatusPolicyViolation, "runtime generation changed")
				_ = upstream.Close(websocket.StatusGoingAway, "runtime generation changed")
				return
			}
		}
	}
}

func requestedWebSocketSubprotocols(header http.Header) []string {
	var result []string
	for _, value := range header.Values("Sec-WebSocket-Protocol") {
		for _, protocol := range strings.Split(value, ",") {
			if protocol = strings.TrimSpace(protocol); protocol != "" {
				result = append(result, protocol)
			}
		}
	}
	return result
}

func copyWebSocket(ctx context.Context, destination, source *websocket.Conn, done chan<- struct{}) {
	defer func() { done <- struct{}{} }()
	for {
		messageType, reader, err := source.Reader(ctx)
		if err != nil {
			return
		}
		writer, err := destination.Writer(ctx, messageType)
		if err != nil {
			return
		}
		if _, err = io.Copy(writer, reader); err != nil {
			_ = writer.Close()
			return
		}
		if err = writer.Close(); err != nil {
			return
		}
	}
}

func sameUpstream(left, right *url.URL) bool {
	return left != nil && right != nil && left.Scheme == right.Scheme && left.Host == right.Host && left.Path == right.Path
}
