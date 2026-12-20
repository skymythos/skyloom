package gateway

import (
	"context"
	"net/http"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// remote 只在连接协商阶段选择传输。SSE 回退前必须确认所有 POST 都明确拒绝该端点。
// 例如 auto + HTTP 405 → 新建 legacy SSE 连接；401、超时或 tools/call 失败均不回退。
func (s *Service) remote(ctx context.Context, source api.Source, headers map[string]string) (*mcp.ClientSession, error) {
	session, _, err := s.remoteTracked(ctx, source, headers)
	return session, err
}

func (s *Service) remoteTracked(ctx context.Context, source api.Source, headers map[string]string) (*mcp.ClientSession, *remoteDiagnostics, error) {
	if invalidTransport(source) {
		return nil, nil, ErrInvalid
	}
	if source.Transport == "sse" {
		return s.connectRemote(ctx, source, headers, true, nil)
	}
	state := &negotiationStatus{}
	session, tracker, err := s.connectRemote(ctx, source, headers, false, state)
	fallback := state.finish()
	if err == nil || source.Transport == "streamable-http" || !fallback {
		return session, tracker, err
	}
	return s.connectRemote(ctx, source, headers, true, nil)
}

func (s *Service) connectRemote(ctx context.Context, source api.Source, headers map[string]string, legacy bool, state *negotiationStatus) (*mcp.ClientSession, *remoteDiagnostics, error) {
	tracker := &remoteDiagnostics{}
	client, err := s.remoteClient(source.URL, headers, source.Query, state, tracker)
	if err != nil {
		return nil, nil, err
	}
	var transport mcp.Transport = &mcp.StreamableClientTransport{Endpoint: source.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}
	if legacy {
		transport = &mcp.SSEClientTransport{Endpoint: source.URL, HTTPClient: client}
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "fusion-mcp-gateway", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		return nil, nil, tracker.failure(err)
	}
	tracker.reset()
	return session, tracker, nil
}

func (s *Service) remoteClient(address string, headers, query map[string]string, state *negotiationStatus, tracker *remoteDiagnostics) (*http.Client, error) {
	origin, err := s.config.Policy.Check(address)
	if err != nil {
		return nil, ErrInvalid
	}
	client := *s.config.Client
	base := client.Transport
	if base == nil {
		base = HTTPClient(s.config.Policy).Transport
	}
	client.Transport = remoteTransport{origin: origin, checkURL: s.checkURL, base: base, headers: headers, query: query, state: state, tracker: tracker}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client, nil
}
