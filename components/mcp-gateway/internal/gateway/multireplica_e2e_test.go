package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type splitReplicaTransport struct {
	getBase  string
	postBase string
	headers  map[string]string
}

func (t splitReplicaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	targetBase := t.getBase
	if r.Method == http.MethodPost {
		targetBase = t.postBase
	}
	u, err := url.Parse(targetBase)
	if err != nil {
		return nil, err
	}
	clone.URL.Scheme = u.Scheme
	clone.URL.Host = u.Host
	clone.Host = u.Host
	for k, v := range t.headers {
		clone.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(clone)
}

func TestMultiReplicaPostgresSEP2640AndCrossReplicaSSEForwardE2E(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("FUSION_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("set FUSION_TEST_DATABASE_URL to run real 2-replica PostgreSQL mcp-gateway E2E")
	}
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	encKey := bytes.Repeat([]byte{0x61}, 32)
	pgStore, err := storage.NewPostgres(t.Context(), pool, encKey)
	if err != nil {
		t.Fatalf("storage.NewPostgres: %v", err)
	}

	upstream, calls := startE2EUpstream(t)
	defer upstream.Close()

	srvA, svcA := startGatewayReplica(t, pgStore, encKey, upstream.URL)
	defer srvA.Close()
	srvB, _ := startGatewayReplica(t, pgStore, encKey, upstream.URL)
	defer srvB.Close()

	req := binding()
	req.Source.AllowedTools = []string{"read"}
	prepared, err := svcA.Prepare(t.Context(), req)
	if err != nil {
		t.Fatalf("Replica A Prepare: %v", err)
	}

	// 1. Streamable HTTP on Replica B (reading PG binding written by Replica A) advertises SEP-2640.
	verifyStreamableHTTPOnReplicaB(t, srvB.URL+"/mcp/"+prepared.ConnectionID, prepared.Headers)

	// 2. Legacy SSE opens GET on Replica A, sends POST messages to Replica B -> signed peer forward -> A.
	verifyCrossReplicaSSEForward(t, srvA.URL, srvB.URL, prepared)
	if calls.Load() != 1 {
		t.Fatalf("expected 1 upstream tool call via cross-replica SSE forwarding, got %d", calls.Load())
	}
}

func startE2EUpstream(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	up := mcp.NewServer(&mcp.Implementation{Name: "e2e-upstream", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: r.Params.Name}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "personal-secret" {
			http.Error(w, "missing upstream credential", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	return srv, &calls
}

func startGatewayReplica(t *testing.T, store storage.Store, signingKey []byte, upstreamURL string) (*httptest.Server, *Service) {
	t.Helper()
	var handler http.Handler
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
	}))
	srv.Start()

	target, _ := url.Parse(upstreamURL)
	upstreamClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			clone := r.Clone(r.Context())
			clone.URL.Scheme = target.Scheme
			clone.URL.Host = target.Host
			clone.Host = target.Host
			return http.DefaultTransport.RoundTrip(clone)
		}),
	}
	policy := mcpskills.DefaultPolicy()
	svc, err := New(Config{
		Store:           store,
		ManagementToken: strings.Repeat("m", 32),
		SigningKey:      signingKey,
		BaseURL:         srv.URL,
		PeerBaseURL:     srv.URL,
		PeerHTTPClient:  srv.Client(),
		SkillsPolicy:    &policy,
		Policy:          mcpendpoint.Policy{AllowPlaintext: true},
		Client:          upstreamClient,
	})
	if err != nil {
		srv.Close()
		t.Fatalf("gateway.New: %v", err)
	}
	handler = svc.Handler()
	return srv, svc
}

func verifyStreamableHTTPOnReplicaB(t *testing.T, endpoint string, headers map[string]string) {
	t.Helper()
	client := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: headers}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "e2e-streamable", Version: "1"}, nil).Connect(
		ctx,
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: client},
		nil,
	)
	if err != nil {
		t.Fatalf("Streamable HTTP connect on Replica B: %v", err)
	}
	defer func() { _ = session.Close() }()
	caps := session.InitializeResult().Capabilities
	if caps == nil || caps.Extensions[mcpskills.ExtensionID] == nil {
		t.Fatalf("Streamable HTTP must advertise %s, got %+v", mcpskills.ExtensionID, caps)
	}
}

func verifyCrossReplicaSSEForward(t *testing.T, urlA, urlB string, prepared api.Prepared) {
	t.Helper()
	client := &http.Client{Transport: splitReplicaTransport{
		getBase:  urlA,
		postBase: urlB,
		headers:  prepared.Headers,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "e2e-sse-peer", Version: "1"}, nil).Connect(
		ctx,
		&mcp.SSEClientTransport{Endpoint: urlA + "/sse/" + prepared.ConnectionID, HTTPClient: client},
		nil,
	)
	if err != nil {
		t.Fatalf("cross-replica SSE connect (GET->A, POST->B): %v", err)
	}
	defer func() { _ = session.Close() }()
	if caps := session.InitializeResult().Capabilities; caps != nil && len(caps.Extensions) != 0 {
		t.Fatalf("legacy SSE must NEVER advertise SEP-2640, got %+v", caps.Extensions)
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("cross-replica SSE CallTool failed: (%+v, %v)", res, err)
	}
}
