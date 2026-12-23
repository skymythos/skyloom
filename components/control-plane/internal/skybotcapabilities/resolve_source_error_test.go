package skybotcapabilities

import (
	"errors"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
)

func TestMapSourceLookupErrorMapsCorruptedBundle(t *testing.T) {
	if got := mapSourceLookupError(capabilityregistry.ErrCorruptedBundle); !errors.Is(got, ErrInvalidSkillBundle) {
		t.Fatalf("got %v, want ErrInvalidSkillBundle", got)
	}
}
