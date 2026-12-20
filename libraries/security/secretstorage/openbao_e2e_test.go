package secretstorage_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
)

func TestOpenBaoRealKVv2ExternalRefAndTransitE2E(t *testing.T) {
	addr := strings.TrimSpace(os.Getenv("FUSION_TEST_OPENBAO_ADDR"))
	token := strings.TrimSpace(os.Getenv("FUSION_TEST_OPENBAO_TOKEN"))
	if addr == "" || token == "" {
		t.Skip("set FUSION_TEST_OPENBAO_ADDR and FUSION_TEST_OPENBAO_TOKEN to run real OpenBao E2E")
	}

	cfg := secretstorage.OpenBaoConfig{
		Address:      addr,
		Token:        token,
		Mount:        "secret",
		KeyPrefix:    "fusion-e2e",
		TransitMount: "transit",
		TransitKey:   "fusion-e2e-key",
	}
	store, err := secretstorage.NewOpenBaoStore(cfg)
	if err != nil {
		t.Fatalf("NewOpenBaoStore: %v", err)
	}

	testOpenBaoManagedCRUD(t, store)
	testOpenBaoExternalReadOnly(t, addr, token, store)
	testOpenBaoTransitKeyProvider(t, addr, token, cfg)
}

func testOpenBaoManagedCRUD(t *testing.T, store *secretstorage.OpenBaoStore) {
	t.Helper()
	scopeA := secretstorage.Scope{OrgID: "org-e2e", WorkspaceID: "ws-e2e", OwnerID: "u-a", Purpose: "vault"}
	scopeB := secretstorage.Scope{OrgID: "org-e2e", WorkspaceID: "ws-e2e", OwnerID: "u-b", Purpose: "vault"}

	ref, err := store.Put(t.Context(), scopeA, []byte("real-openbao-secret-val"))
	if err != nil || !strings.HasPrefix(string(ref), "openbao://") {
		t.Fatalf("Put = (%q, %v)", ref, err)
	}
	got, err := store.Get(t.Context(), scopeA, ref)
	if err != nil || string(got) != "real-openbao-secret-val" {
		t.Fatalf("Get = (%q, %v)", got, err)
	}
	if _, err := store.Get(t.Context(), scopeB, ref); !errors.Is(err, secretstorage.ErrScopeMismatch) {
		t.Fatalf("cross-owner Get want ErrScopeMismatch, got %v", err)
	}
	if err := store.Rotate(t.Context(), scopeA, ref); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if err := store.Delete(t.Context(), scopeA, ref); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(t.Context(), scopeA, ref); !errors.Is(err, secretstorage.ErrNotFound) {
		t.Fatalf("Get after Delete want ErrNotFound, got %v", err)
	}
}

func testOpenBaoExternalReadOnly(t *testing.T, addr, token string, store *secretstorage.OpenBaoStore) {
	t.Helper()
	seedOpenBaoJSON(t, addr, token, http.MethodPost, "/v1/secret/data/corp/prod-api", map[string]any{
		"data": map[string]string{"token": "corp-preexisting-token-99"},
	})
	scope := secretstorage.Scope{OrgID: "org-e2e", OwnerID: "u-a", Purpose: "vault"}
	extRef := secretstorage.SecretRef("ext-openbao://secret/corp/prod-api#token")
	if err := store.ValidateExternalRef(t.Context(), scope, extRef); err != nil {
		t.Fatalf("ValidateExternalRef: %v", err)
	}
	val, err := store.Get(t.Context(), scope, extRef)
	if err != nil || string(val) != "corp-preexisting-token-99" {
		t.Fatalf("Get external = (%q, %v)", val, err)
	}
	if err := store.Delete(t.Context(), scope, extRef); !errors.Is(err, secretstorage.ErrUnsupportedProvider) {
		t.Fatalf("Delete ext-openbao:// must fail closed, got %v", err)
	}
}

func testOpenBaoTransitKeyProvider(t *testing.T, addr, token string, cfg secretstorage.OpenBaoConfig) {
	t.Helper()
	seedOpenBaoJSON(t, addr, token, http.MethodPost, "/v1/sys/mounts/transit", map[string]any{"type": "transit"})
	seedOpenBaoJSON(t, addr, token, http.MethodPost, "/v1/transit/keys/fusion-e2e-key", map[string]any{"derived": true})

	kp, err := secretstorage.NewOpenBaoTransitKeyProvider(cfg)
	if err != nil {
		t.Fatalf("NewOpenBaoTransitKeyProvider: %v", err)
	}
	aad := []byte("org=org-e2e|ws=ws-e2e|owner=u-a|purpose=vault")
	ver1, ct1, err := kp.Wrap(t.Context(), []byte("transit-secret-v1"), aad)
	if err != nil || ver1 == "" || !strings.HasPrefix(ct1, "vault:v") {
		t.Fatalf("Transit Wrap v1 = (%q, %q, %v)", ver1, ct1, err)
	}
	plain1, err := kp.Unwrap(t.Context(), ver1, ct1, aad)
	if err != nil || string(plain1) != "transit-secret-v1" {
		t.Fatalf("Transit Unwrap v1 = (%q, %v)", plain1, err)
	}
	if _, err := kp.Unwrap(t.Context(), ver1, ct1, []byte("tampered-aad")); err == nil {
		t.Fatal("Transit Unwrap with tampered AAD must fail")
	}

	// Rotate Transit key and verify v1 ciphertext still unwraps while new wraps use v2.
	seedOpenBaoJSON(t, addr, token, http.MethodPost, "/v1/transit/keys/fusion-e2e-key/rotate", nil)
	ver2, ct2, err := kp.Wrap(t.Context(), []byte("transit-secret-v2"), aad)
	if err != nil || ver2 == ver1 {
		t.Fatalf("Transit Wrap after rotate = (%q, %q, %v)", ver2, ct2, err)
	}
	if oldPlain, err := kp.Unwrap(t.Context(), ver1, ct1, aad); err != nil || string(oldPlain) != "transit-secret-v1" {
		t.Fatalf("old v1 ciphertext must still unwrap after key rotation: (%q, %v)", oldPlain, err)
	}
	if newPlain, err := kp.Unwrap(t.Context(), ver2, ct2, aad); err != nil || string(newPlain) != "transit-secret-v2" {
		t.Fatalf("new v2 ciphertext unwrap = (%q, %v)", newPlain, err)
	}
}

func seedOpenBaoJSON(t *testing.T, addr, token, method, path string, body any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, strings.TrimRight(addr, "/")+path, &buf)
	if err != nil {
		t.Fatalf("build request %s: %v", path, err)
	}
	req.Header.Set("X-Vault-Token", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("OpenBao %s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Ignore 400 "path is already in use" on idempotent mount setup.
	if resp.StatusCode >= 300 && (path != "/v1/sys/mounts/transit" || resp.StatusCode != http.StatusBadRequest) {
		t.Fatalf("OpenBao %s %s status=%d", method, path, resp.StatusCode)
	}
}
