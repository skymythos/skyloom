package secretlease

import (
	"bytes"
	"errors"
	"testing"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestNewPostgresBrokerRequiresDurableDependencies(t *testing.T) {
	keys, err := llmgateway.NewAESKeyProvider("test-v1", testKey())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = NewPostgresBroker(nil, keys); err == nil {
		t.Fatal("NewPostgresBroker(nil pool) error = nil")
	}
	if _, err = NewPostgresBroker(nil, nil); err == nil {
		t.Fatal("NewPostgresBroker(nil dependencies) error = nil")
	}
}

func TestLeaseAADIsCanonicalAndBindsOpaqueMetadata(t *testing.T) {
	reference := sandbox.SecretLeaseRef{
		LeaseID:   "lease_1",
		Audience:  "runner:sandbox-1",
		ExpiresAt: time.UnixMilli(123456789),
		OneTime:   true,
		Bindings:  []string{"TOKEN", "PASSWORD"},
	}
	reordered := reference
	reordered.Bindings = []string{"PASSWORD", "TOKEN"}
	if !bytes.Equal(leaseAAD(reference), leaseAAD(reordered)) {
		t.Fatal("lease AAD depends on binding order")
	}
	tampered := reference
	tampered.Audience = "runner:sandbox-2"
	if bytes.Equal(leaseAAD(reference), leaseAAD(tampered)) {
		t.Fatal("lease AAD does not bind audience")
	}
}

func TestEncryptedMaterialRoundTripRejectsMetadataTampering(t *testing.T) {
	keys, err := llmgateway.NewAESKeyProvider("test-v1", testKey())
	if err != nil {
		t.Fatal(err)
	}
	broker := &PostgresBroker{keys: keys, now: time.Now}
	reference := sandbox.SecretLeaseRef{
		LeaseID: "lease_1", Audience: "runner:sandbox-1", ExpiresAt: time.Now().Add(time.Minute),
		OneTime: true, Bindings: []string{"TOKEN"},
	}
	ciphertext, err := broker.encrypt(t.Context(), reference, sandbox.SecretMaterial{"TOKEN": []byte("never-plaintext")})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(ciphertext), []byte("never-plaintext")) {
		t.Fatal("ciphertext contains plaintext material")
	}
	lease := storedLease{reference: reference, keyVersion: keys.Version(), ciphertext: ciphertext}
	material, err := broker.decrypt(t.Context(), lease)
	if err != nil || string(material["TOKEN"]) != "never-plaintext" {
		t.Fatalf("decrypt() = %#v, %v", material, err)
	}
	lease.reference.Audience = "runner:sandbox-2"
	if _, err = broker.decrypt(t.Context(), lease); err == nil {
		t.Fatal("decrypt(tampered metadata) error = nil")
	}
}

func TestValidateExchangePreservesPublicErrorSemantics(t *testing.T) {
	now := time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)
	reference := sandbox.SecretLeaseRef{
		LeaseID: "lease_1", Audience: "runner:sandbox-1", ExpiresAt: now.Add(time.Minute),
		OneTime: true, Bindings: []string{"TOKEN"},
	}
	base := storedLease{reference: reference, keyVersion: "v1", ciphertext: "ciphertext"}

	revoked := base
	revoked.revoked = true
	if err := validateExchange(revoked, reference, reference.Audience, now); !errors.Is(err, sandbox.ErrSecretLeaseRevoked) {
		t.Fatalf("validateExchange(revoked) = %v", err)
	}
	if err := validateExchange(base, reference, "wrong", now); !errors.Is(err, sandbox.ErrSecretLeaseAudience) {
		t.Fatalf("validateExchange(audience) = %v", err)
	}
	tampered := reference
	tampered.Bindings = []string{"PASSWORD"}
	if err := validateExchange(base, tampered, reference.Audience, now); !errors.Is(err, sandbox.ErrSecretLeaseNotFound) {
		t.Fatalf("validateExchange(tampered) = %v", err)
	}
	expired := base
	expired.reference.ExpiresAt = now
	reference.ExpiresAt = now
	if err := validateExchange(expired, reference, reference.Audience, now); !errors.Is(err, sandbox.ErrSecretLeaseExpired) {
		t.Fatalf("validateExchange(expired) = %v", err)
	}
}

func TestValidateMaterialDoesNotLeakSecretValues(t *testing.T) {
	_, _, err := validateMaterial(sandbox.SecretMaterial{"TOKEN": nil})
	if err == nil {
		t.Fatal("validateMaterial(empty value) error = nil")
	}
	if bytes.Contains([]byte(err.Error()), []byte("super-secret")) {
		t.Fatalf("validation error leaked material: %v", err)
	}
}

func testKey() []byte {
	return []byte("0123456789abcdef0123456789abcdef")
}
