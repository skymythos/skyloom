package llmgateway

import (
	"context"
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type managedWriteRepository struct {
	Repository
	beforeWrite func()
}

func (r *managedWriteRepository) SaveCredential(ctx context.Context, value encryptedCredential, expected uint64) (encryptedCredential, error) {
	if r.beforeWrite != nil {
		callback := r.beforeWrite
		r.beforeWrite = nil
		callback()
	}
	return r.Repository.SaveCredential(ctx, value, expected)
}

// 并发端点编辑发生在检查后、密文写入前，仍不能把远端 Key 绑定到新端点。
func TestManagedDeliveryUsesValidatedEndpointSnapshot(t *testing.T) {
	r := fileRegistry(t)
	saveFrozenGateway(t, r)
	value, err := r.GetAdmin(frozenAdmin(t), "apigo")
	if err != nil {
		t.Fatal(err)
	}
	baseURL := value.BaseURL
	repository := &managedWriteRepository{Repository: r.repository}
	repository.beforeWrite = func() {
		value.BaseURL = "https://changed.example.test/v1"
		if _, err := repository.SaveGateway(t.Context(), value, value.Revision); err != nil {
			t.Fatal(err)
		}
	}
	r.repository = repository
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	if _, err = r.EnsureManagedCurrent(ctx, SetCredentialRequest{GatewayID: "apigo", APIKey: "managed-key"}, baseURL); err != nil {
		t.Fatal(err)
	}
	states, err := r.StatusCurrent(ctx, "apigo")
	if err != nil || !states[0].NeedsReauthorization || states[0].Configured {
		t.Fatalf("changed endpoint reauthorized: %+v %v", states, err)
	}
	if _, err = r.ResolveUserCredential(ctx, "user-a", "apigo", 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal(err)
	}
}

// 手工写入抢先完成后，托管写入的 CAS 必须失败，不能以重试覆盖人的选择。
func TestManagedDeliveryCASDoesNotOverwriteConcurrentUserKey(t *testing.T) {
	r := fileRegistry(t)
	saveFrozenGateway(t, r)
	value, err := r.GetAdmin(frozenAdmin(t), "apigo")
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	repository := &managedWriteRepository{Repository: r.repository}
	repository.beforeWrite = func() {
		manual := NewService(repository.Repository, r.keys)
		if _, err := manual.SetCurrent(ctx, SetCredentialRequest{GatewayID: "apigo", APIKey: "manual-choice"}); err != nil {
			t.Fatal(err)
		}
	}
	r.repository = repository
	if _, err = r.EnsureManagedCurrent(ctx, SetCredentialRequest{GatewayID: "apigo", APIKey: "managed-key"}, value.BaseURL); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal(err)
	}
	secret, err := r.ResolveUserCredential(ctx, "user-a", "apigo", 1)
	if err != nil || secret != "manual-choice" {
		t.Fatal("concurrent user credential was overwritten")
	}
}

func TestManagedDeliveryRejectsMalformedSecretsAndUnauthorizedCaller(t *testing.T) {
	r := fileRegistry(t)
	saveFrozenGateway(t, r)
	value, err := r.GetAdmin(frozenAdmin(t), "apigo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.EnsureManagedCurrent(t.Context(), SetCredentialRequest{GatewayID: "apigo", APIKey: "key"}, value.BaseURL); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = r.EnsureManagedPlatform(t.Context(), SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "key"}, value.BaseURL); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	for _, secret := range []string{"", " spaced ", "key\nheader"} {
		if _, err = r.EnsureManagedCurrent(ctx, SetCredentialRequest{GatewayID: "apigo", APIKey: secret}, value.BaseURL); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
}
