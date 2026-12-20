package sessiongateway

import (
	"context"
	"net"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/coder/websocket"
)

func dialCodexOwner(ctx context.Context, ownerSocket string) (*websocket.Conn, func(), error) {
	transport := &http.Transport{
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(dialCtx, "unix", ownerSocket)
		},
	}
	upstream, resp, err := websocket.Dial(ctx, "ws://codex-owner/", &websocket.DialOptions{
		HTTPClient: safehttp.NewStreamingWithTransport(transport),
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		transport.CloseIdleConnections()
		return nil, nil, err
	}
	return upstream, transport.CloseIdleConnections, nil
}
