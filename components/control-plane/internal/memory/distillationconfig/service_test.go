package distillationconfig

import (
	"context"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type configStore struct {
	config Configuration
}

func (r *configStore) Load(context.Context) (Configuration, error) { return r.config, nil }
func (r *configStore) Save(_ context.Context, v Configuration, expected uint64) (Configuration, error) {
	if expected != r.config.Revision {
		return Configuration{}, ErrRevisionConflict
	}
	r.config = v
	return v, nil
}

func TestCanConfigureContext(t *testing.T) {
	activeMember := iam.Principal{SubjectID: "u-custom", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember}
	ops := iam.Principal{SubjectID: "u-ops", Status: iam.UserActive, PlatformRole: iam.PlatformRoleOperations}
	inactive := iam.Principal{SubjectID: "u-off", Status: iam.UserDeactivated, PlatformRole: iam.PlatformRoleMember}
	grantCtx := iam.WithAuthorizerGrant(t.Context(), iam.GrantPlatformCapabilitiesManage, "")

	if CanConfigureContext(t.Context(), activeMember) {
		t.Fatal("expected ungranted member to be denied")
	}
	if !CanConfigureContext(grantCtx, activeMember) {
		t.Fatal("expected active member with GrantPlatformCapabilitiesManage to be allowed")
	}
	if CanConfigureContext(t.Context(), ops) {
		t.Fatal("expected operations without grant to be denied")
	}
	if CanConfigureContext(grantCtx, inactive) {
		t.Fatal("expected disabled user with grant to be denied")
	}
}
