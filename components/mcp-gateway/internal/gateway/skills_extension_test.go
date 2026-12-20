package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
)

func TestServerCapabilitiesSEP2640TransportGating(t *testing.T) {
	t.Parallel()

	streamableCaps := serverCapabilitiesForTransport(mcpskills.TransportStreamableHTTP, mcpskills.DefaultPolicy())
	if _, ok := streamableCaps.Extensions[mcpskills.ExtensionID]; !ok {
		t.Fatalf("Streamable HTTP must advertise %s extension: %+v", mcpskills.ExtensionID, streamableCaps.Extensions)
	}

	sseCaps := serverCapabilitiesForTransport(mcpskills.TransportLegacySSE, mcpskills.DefaultPolicy())
	if len(sseCaps.Extensions) != 0 {
		t.Fatalf("Legacy SSE must NEVER advertise SEP-2640 extension, got %+v", sseCaps.Extensions)
	}

	disabledCaps := serverCapabilitiesForTransport(mcpskills.TransportStreamableHTTP, mcpskills.Policy{SkillsEnabled: false, AllowScripts: false})
	if len(disabledCaps.Extensions) != 0 {
		t.Fatalf("Disabled skills policy must not advertise extension, got %+v", disabledCaps.Extensions)
	}
}

func TestSSESessionRouteSigningAndCrossReplicaForward(t *testing.T) {
	t.Parallel()

	key := bytes.Repeat([]byte{0x44}, 32)
	token := encodeSSESessionRoute(key, "http://10.0.0.12:8093", "sess-abc")
	if !strings.HasPrefix(token, "p1.") {
		t.Fatalf("expected signed route prefix p1., got %q", token)
	}
	peer, sess, ok := decodeSSESessionRoute(key, token)
	if !ok || peer != "http://10.0.0.12:8093" || sess != "sess-abc" {
		t.Fatalf("decodeSSESessionRoute = (%q, %q, %v)", peer, sess, ok)
	}
	if _, _, ok := decodeSSESessionRoute(bytes.Repeat([]byte{0x99}, 32), token); ok {
		t.Fatal("forged signature must fail validation")
	}

	var forwarded bool
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(ssePeerForwardHeader) != "1" {
			t.Error("missing peer hop header")
		}
		forwarded = true
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("accepted"))
	}))
	defer peerSrv.Close()

	gw := &sseGateway{peerClient: peerSrv.Client()}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sse/id-1/"+token, strings.NewReader(`{"jsonrpc":"2.0"}`))
	if !gw.forwardToPeer(rec, req, peerSrv.URL) || !forwarded || rec.Code != http.StatusAccepted {
		t.Fatalf("forwardToPeer forwarded=%v code=%d", forwarded, rec.Code)
	}

	// Second hop is blocked to prevent infinite forwarding loops.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/sse/id-1/"+token, nil)
	req2.Header.Set(ssePeerForwardHeader, "1")
	if gw.forwardToPeer(rec2, req2, peerSrv.URL) {
		t.Fatal("must refuse forwarding when hop header already present")
	}
}
