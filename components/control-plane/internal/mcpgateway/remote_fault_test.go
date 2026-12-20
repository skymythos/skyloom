package mcpgateway

import (
	"errors"
	"strings"
	"testing"
)

func TestGatewayFailurePreservesSafeDiagnostic(t *testing.T) {
	for _, code := range []string{"upstream_http_error", "upstream_timeout", "upstream_dns_error", "upstream_tls_error", "upstream_connection_failed", "upstream_protocol_error", "upstream_invalid_response", "upstream_limit_exceeded"} {
		err := gatewayFailure([]byte(`{"code":"` + code + `","info":"personal-secret","upstreamStatus":401,"rpcCode":-32042}`))
		var failure *Failure
		if !errors.As(err, &failure) || failure.Code != code || failure.UpstreamStatus != 401 || failure.RPCCode != -32042 || strings.Contains(err.Error(), "personal-secret") {
			t.Fatalf("failure %v", err)
		}
	}
	if !errors.Is(gatewayFailure([]byte(`{"code":"personal-secret"}`)), ErrUnavailable) {
		t.Fatal("untrusted code accepted")
	}
}
