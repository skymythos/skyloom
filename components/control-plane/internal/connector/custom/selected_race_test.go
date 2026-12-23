package customconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type selectedDecryptHook struct {
	customconnector.SecretCipher
	afterDecrypt func()
}

func (c *selectedDecryptHook) Unwrap(ctx context.Context, version, value string, aad []byte) ([]byte, error) {
	material, err := c.SecretCipher.Unwrap(ctx, version, value, aad)
	if c.afterDecrypt != nil {
		hook := c.afterDecrypt
		c.afterDecrypt = nil
		hook()
	}
	return material, err
}

func TestResolveSelectedRejectsRevocationDuringDecryption(t *testing.T) {
	for _, change := range []string{"revoke", "configuration", "reauthorize"} {
		t.Run(change, func(t *testing.T) {
			svc, repo, owner := authorizedFixture(t)
			internal := svc.(*customconnector.ServiceImpl)
			ctx := identity.WithPrincipal(t.Context(), owner)
			customconnector.SetCipher(internal, &selectedDecryptHook{SecretCipher: customconnector.GetCipher(internal), afterDecrypt: func() {
				current, err := repo.GetAuthorization(ctx, owner.SubjectID, "workspace-a", "internal-sso")
				if err != nil {
					t.Fatal(err)
				}
				switch change {
				case "revoke":
					_, err = svc.Revoke(ctx, owner, "workspace-a", "internal-sso", current.Revision)
				case "configuration":
					configuration, getErr := repo.GetConnector(ctx, "workspace-a", "internal-sso")
					if getErr != nil {
						t.Fatal(getErr)
					}
					configuration.Name = "Changed configuration"
					_, err = repo.SaveConnector(ctx, configuration, nil, configuration.Revision)
				case "reauthorize":
					raw, encodeErr := json.Marshal(customconnector.TokenGrant{AccessToken: "new-authorization"})
					if encodeErr != nil {
						t.Fatal(encodeErr)
					}
					ciphertext, wrapErr := customconnector.GetCipher(internal).Wrap(ctx, raw, customconnector.CredentialAAD(owner.SubjectID, "workspace-a", "internal-sso", current.Revision+1))
					if wrapErr != nil {
						t.Fatal(wrapErr)
					}
					current.Token = customconnector.TokenEnvelope{KeyVersion: customconnector.GetCipher(internal).Version(), Ciphertext: ciphertext}
					_, err = repo.SaveAuthorization(ctx, current, current.Revision)
				}
				if err != nil {
					t.Fatal(err)
				}
			}})
			_, material, err := svc.ResolveSelected(ctx, owner.SubjectID, "workspace-a", "internal-sso")
			if !errors.Is(err, customconnector.ErrAuthorization) || len(material) != 0 {
				t.Fatal("authorization changed during decryption but the old token was delivered", err)
			}
		})
	}
}
