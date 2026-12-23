package application

import (
	"net"
	"net/http"
	"path"
	"strings"
)

// newWebhookHandler limits the public listener to provider event callbacks.
// The existing application mux owns the handlers and their signature checks.
func newWebhookHandler(application http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /hooks/cowork/", application)
	mux.Handle("POST /hooks/connectors/", application)
	mux.Handle("POST /api/v1/autopilot/im/connections/{connectionId}/events", application)
	return mux
}

// excludeWebhookPaths keeps callback routes off the business listener, including
// encoded paths and paths that ServeMux would otherwise clean or redirect.
func excludeWebhookPaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean(r.URL.Path)
		if p == "/hooks/cowork" || strings.HasPrefix(p, "/hooks/cowork/") ||
			p == "/hooks/connectors" || strings.HasPrefix(p, "/hooks/connectors/") ||
			(strings.HasPrefix(p, "/api/v1/autopilot/im/connections/") && strings.HasSuffix(p, "/events")) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func startWebhookServer(life *lifecycle, stop func(), server *http.Server) error {
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return failStartup(2, "listen for webhooks", err)
	}
	life.OnStop(func() { _ = server.Close() })
	life.Go("webhook-server", func() {
		serveUntilClosed("serve webhooks", stop, func() error { return server.Serve(listener) })
	})
	return nil
}
