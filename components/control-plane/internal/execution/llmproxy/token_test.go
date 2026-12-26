package llmproxy

import (
	"testing"
)

func TestSignAndVerifyRoundTripAndTamperRejection(t *testing.T) {
	t.Parallel()
	key := []byte("0123456789abcdef0123456789abcdef")
	tok, err := Sign(key, Claims{Kind: "dev-cli", UserID: "u-1", SandboxID: "dev-1", CLI: "codex", GatewayID: "gw-1", Model: "m-1", Protocol: "openai-responses"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(key, tok)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "dev-cli" || got.UserID != "u-1" || got.SandboxID != "dev-1" || got.GatewayID != "gw-1" || got.Model != "m-1" {
		t.Fatalf("unexpected claims: %#v", got)
	}
	if _, err := Verify([]byte("fedcba9876543210fedcba9876543210"), tok); err == nil {
		t.Fatal("expected tamper/wrong-key error")
	}
	if _, err := Verify(key, tok+"x"); err == nil {
		t.Fatal("expected modified signature error")
	}
}
