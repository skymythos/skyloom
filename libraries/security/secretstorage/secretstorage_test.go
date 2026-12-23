package secretstorage_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
)

func TestLocalAESKeyProviderRotationAndAADIsolation(t *testing.T) {
	t.Parallel()

	keyV1 := bytes.Repeat([]byte{0x11}, 32)
	keyV2 := bytes.Repeat([]byte{0x22}, 32)
	provider, err := secretstorage.NewLocalAESKeyProvider("local-v1", map[string][]byte{"local-v1": keyV1})
	if err != nil {
		t.Fatalf("NewLocalAESKeyProvider: %v", err)
	}
	if provider.Name() != "local-aes-multi" || provider.ActiveVersion() != "local-v1" {
		t.Fatalf("unexpected provider identity: name=%s ver=%s", provider.Name(), provider.ActiveVersion())
	}

	aad := []byte("org-1|ws-1|user-1|llm")
	ver1, ct1, err := provider.Wrap(t.Context(), []byte("sk-old-secret"), aad)
	if err != nil || ver1 != "local-v1" {
		t.Fatalf("Wrap v1 = (%q, %v)", ver1, err)
	}

	if err := provider.RotateActive("local-v2", keyV2); err != nil {
		t.Fatalf("RotateActive: %v", err)
	}
	if provider.ActiveVersion() != "local-v2" {
		t.Fatalf("expected active local-v2, got %q", provider.ActiveVersion())
	}

	// Historical v1 ciphertext remains readable after rotation to v2.
	plain1, err := provider.Unwrap(t.Context(), ver1, ct1, aad)
	if err != nil || string(plain1) != "sk-old-secret" {
		t.Fatalf("Unwrap historical v1 = (%q, %v)", plain1, err)
	}

	ver2, ct2, err := provider.Wrap(t.Context(), []byte("sk-new-secret"), aad)
	if err != nil || ver2 != "local-v2" {
		t.Fatalf("Wrap v2 = (%q, %v)", ver2, err)
	}
	plain2, err := provider.Unwrap(t.Context(), ver2, ct2, aad)
	if err != nil || string(plain2) != "sk-new-secret" {
		t.Fatalf("Unwrap v2 = (%q, %v)", plain2, err)
	}

	// Wrong AAD or unknown version must fail closed.
	if _, err := provider.Unwrap(t.Context(), ver2, ct2, []byte("org-1|ws-2|user-1|llm")); !errors.Is(err, secretstorage.ErrKeyUnavailable) {
		t.Fatalf("expected ErrKeyUnavailable on wrong AAD, got %v", err)
	}
	if _, err := provider.Unwrap(t.Context(), "local-v99", ct2, aad); !errors.Is(err, secretstorage.ErrKeyUnavailable) {
		t.Fatalf("expected ErrKeyUnavailable on unknown version, got %v", err)
	}
}

func TestEnvelopeStoreLifecycleScopeIsolationAndRotate(t *testing.T) {
	t.Parallel()

	keys, err := secretstorage.NewLocalAESKeyProvider("local-v1", map[string][]byte{
		"local-v1": bytes.Repeat([]byte{0x31}, 32),
	})
	if err != nil {
		t.Fatalf("NewLocalAESKeyProvider: %v", err)
	}
	repo := secretstorage.NewMemoryRepository()
	store, err := secretstorage.NewEnvelopeStore(repo, keys)
	if err != nil {
		t.Fatalf("NewEnvelopeStore: %v", err)
	}

	scopeA := secretstorage.Scope{OrgID: "org-1", WorkspaceID: "ws-a", OwnerID: "u-1", Purpose: "vault"}
	scopeB := secretstorage.Scope{OrgID: "org-1", WorkspaceID: "ws-b", OwnerID: "u-1", Purpose: "vault"}

	ref, err := store.Put(t.Context(), scopeA, []byte("ghp_secret_value"))
	if err != nil || !strings.HasPrefix(string(ref), "pg-encrypted://") {
		t.Fatalf("Put = (%q, %v)", ref, err)
	}

	got, err := store.Get(t.Context(), scopeA, ref)
	if err != nil || string(got) != "ghp_secret_value" {
		t.Fatalf("Get = (%q, %v)", got, err)
	}
	if _, err := store.Get(t.Context(), scopeB, ref); !errors.Is(err, secretstorage.ErrScopeMismatch) {
		t.Fatalf("cross-workspace Get must fail with ErrScopeMismatch, got %v", err)
	}
	if err := store.ValidateExternalRef(t.Context(), scopeA, "ext-openbao://secret/foo#bar"); !errors.Is(err, secretstorage.ErrUnsupportedProvider) {
		t.Fatalf("ValidateExternalRef expected ErrUnsupportedProvider, got %v", err)
	}

	// Rotate KEK to v2 and re-encrypt stored record.
	if err := keys.RotateActive("local-v2", bytes.Repeat([]byte{0x42}, 32)); err != nil {
		t.Fatalf("RotateActive: %v", err)
	}
	if err := store.Rotate(t.Context(), scopeA, ref); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	_, id, _ := secretstorage.ParseSecretRef(ref)
	rec, err := repo.GetRecord(t.Context(), id)
	if err != nil || rec.KeyVersion != "local-v2" {
		t.Fatalf("expected rotated record version local-v2, got %+v err=%v", rec, err)
	}
	gotAfterRotate, err := store.Get(t.Context(), scopeA, ref)
	if err != nil || string(gotAfterRotate) != "ghp_secret_value" {
		t.Fatalf("Get after rotate = (%q, %v)", gotAfterRotate, err)
	}

	if err := store.Delete(t.Context(), scopeB, ref); !errors.Is(err, secretstorage.ErrScopeMismatch) {
		t.Fatalf("cross-workspace Delete must fail, got %v", err)
	}
	if err := store.Delete(t.Context(), scopeA, ref); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(t.Context(), scopeA, ref); !errors.Is(err, secretstorage.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestOpenBaoStoreAndTransitKeyProvider(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	kvData := map[string]map[string]any{
		"team/data/prod/stripe": {"api_key": "sk_live_external_999"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != "bao-root-tok" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/v1/")
		if strings.HasPrefix(path, "transit/encrypt/") {
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]string{"ciphertext": "vault:v2:" + req["plaintext"] + ":" + req["context"]},
			})
			return
		}
		if strings.HasPrefix(path, "transit/decrypt/") {
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			parts := strings.Split(req["ciphertext"], ":")
			if len(parts) != 4 || parts[3] != req["context"] {
				http.Error(w, "bad context", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]string{"plaintext": parts[2]},
			})
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			var body struct {
				Data map[string]any `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			kvData[path] = body.Data
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			val, ok := kvData[path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": val}})
		case http.MethodDelete:
			dataKey := strings.Replace(path, "/metadata/", "/data/", 1)
			delete(kvData, dataKey)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	cfg := secretstorage.OpenBaoConfig{
		Address: srv.URL, Token: "bao-root-tok", Mount: "secret", KeyPrefix: "fusion", TransitKey: "fusion-kek",
	}
	store, err := secretstorage.NewOpenBaoStore(cfg)
	if err != nil {
		t.Fatalf("NewOpenBaoStore: %v", err)
	}
	scopeA := secretstorage.Scope{OrgID: "org-1", WorkspaceID: "ws-1", Purpose: "vault"}
	scopeB := secretstorage.Scope{OrgID: "org-1", WorkspaceID: "ws-2", Purpose: "vault"}

	ref, err := store.Put(t.Context(), scopeA, []byte("super-secret-bao"))
	if err != nil || !strings.HasPrefix(string(ref), "openbao://") {
		t.Fatalf("Put openbao = (%q, %v)", ref, err)
	}
	got, err := store.Get(t.Context(), scopeA, ref)
	if err != nil || string(got) != "super-secret-bao" {
		t.Fatalf("Get openbao = (%q, %v)", got, err)
	}
	if _, err := store.Get(t.Context(), scopeB, ref); !errors.Is(err, secretstorage.ErrScopeMismatch) {
		t.Fatalf("expected ErrScopeMismatch across scopes, got %v", err)
	}
	if err := store.Rotate(t.Context(), scopeA, ref); err != nil {
		t.Fatalf("Rotate openbao: %v", err)
	}

	// Read-only ext-openbao:// external reference.
	extRef := secretstorage.SecretRef("ext-openbao://team/prod/stripe#api_key")
	if err := store.ValidateExternalRef(t.Context(), scopeA, extRef); err != nil {
		t.Fatalf("ValidateExternalRef: %v", err)
	}
	extVal, err := store.Get(t.Context(), scopeA, extRef)
	if err != nil || string(extVal) != "sk_live_external_999" {
		t.Fatalf("Get external = (%q, %v)", extVal, err)
	}
	if err := store.Delete(t.Context(), scopeA, extRef); !errors.Is(err, secretstorage.ErrUnsupportedProvider) {
		t.Fatalf("Delete on ext-openbao must be rejected, got %v", err)
	}
	if err := store.Delete(t.Context(), scopeA, ref); err != nil {
		t.Fatalf("Delete openbao: %v", err)
	}

	// Transit KeyProvider Wrap/Unwrap with AAD verification.
	transit, err := secretstorage.NewOpenBaoTransitKeyProvider(cfg)
	if err != nil {
		t.Fatalf("NewOpenBaoTransitKeyProvider: %v", err)
	}
	ver, ct, err := transit.Wrap(t.Context(), []byte("dek-bytes"), []byte("aad-1"))
	if err != nil || ver != "transit-v2" {
		t.Fatalf("Transit Wrap = (%q, %q, %v)", ver, ct, err)
	}
	plain, err := transit.Unwrap(t.Context(), ver, ct, []byte("aad-1"))
	if err != nil || string(plain) != "dek-bytes" {
		t.Fatalf("Transit Unwrap = (%q, %v)", plain, err)
	}
	if _, err := transit.Unwrap(t.Context(), ver, ct, []byte("aad-wrong")); !errors.Is(err, secretstorage.ErrKeyUnavailable) {
		t.Fatalf("Transit Unwrap wrong AAD expected ErrKeyUnavailable, got %v", err)
	}
	_ = base64.StdEncoding // keep import usage clear
}
