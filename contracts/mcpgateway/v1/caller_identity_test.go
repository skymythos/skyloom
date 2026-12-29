package mcpgateway

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCallerIdentitySignVerifyAndAntiSpoofing(t *testing.T) {
	signingKey := []byte(strings.Repeat("k", 32))
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	identity := VerifiedCallerIdentity{
		ActorUserID:       "user-sales-wang",
		DisplayName:       "王磊",
		Email:             "wanglei@example.com",
		WorkspaceID:       "ws-finance",
		EmployeeID:        "emp-audit",
		SessionID:         "sess-01",
		CredentialMode:    "workspace",
		TriggerMode:       "interactive",
		ExternalProvider:  "feishu",
		ExternalTenantKey: "tenant-1",
		ExternalOpenID:    "ou_123",
		ExternalUnionID:   "on_456",
		ExternalChatID:    "oc_789",
	}
	signed, err := SignCallerIdentityHeaders(identity, signingKey, now)
	if err != nil {
		t.Fatalf("SignCallerIdentityHeaders failed: %v", err)
	}
	header := http.Header{}
	header.Set("X-Fusion-Caller-Spoof", "admin")
	header.Set("x-fusion-caller-context", "forged")
	StripCallerIdentityHeaders(header)
	if len(header) != 0 {
		t.Fatalf("expected spoofed headers stripped, got %v", header)
	}
	for k, v := range signed {
		header.Set(k, v)
	}
	verified, err := VerifyCallerIdentityHeaders(header, signingKey, now.Add(30*time.Second), 5*time.Minute)
	if err != nil {
		t.Fatalf("VerifyCallerIdentityHeaders failed: %v", err)
	}
	if !verified.Equal(identity) {
		t.Fatalf("verified identity mismatch: got %+v want %+v", verified, identity)
	}
	if _, err := VerifyCallerIdentityHeaders(header, []byte(strings.Repeat("x", 32)), now, 5*time.Minute); !errors.Is(err, ErrCallerIdentityInvalid) {
		t.Fatalf("expected wrong key to fail with invalid, got %v", err)
	}
	if _, err := VerifyCallerIdentityHeaders(header, signingKey, now.Add(10*time.Minute), 5*time.Minute); !errors.Is(err, ErrCallerIdentityExpired) {
		t.Fatalf("expected stale timestamp to fail with expired, got %v", err)
	}
}
