package developmentenvironment

import (
	"errors"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"testing"
	"time"
)

func TestBrowserPreviewEndpointPreservesTargetOwnership(t *testing.T) {
	now := time.Now()
	repository := newMemoryPersonalEnvironmentRepository()
	provider := &personalFakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.0.0.8", ObservedGeneration: 3}}
	service := newPersonalService(t, repository, provider, &now)
	owner := identity.Principal{SubjectID: "owner"}
	created, err := service.Create(t.Context(), owner, CreateRequest{Name: "preview"})
	if err != nil {
		t.Fatal(err)
	}
	base, generation, err := service.BrowserPreviewEndpoint(t.Context(), owner, created.ID)
	if err != nil || base != "http://10.0.0.8:8081" || generation != 3 {
		t.Fatalf("%s %d %v", base, generation, err)
	}
	for _, tc := range []struct {
		p    identity.Principal
		id   string
		want error
	}{{owner, "", ErrInvalid}, {owner, "foreign", ErrNotFound}, {identity.Principal{SubjectID: "other"}, created.ID, ErrNotFound}, {identity.Principal{}, created.ID, ErrForbidden}} {
		if _, _, err = service.BrowserPreviewEndpoint(t.Context(), tc.p, tc.id); !errors.Is(err, tc.want) {
			t.Fatalf("%s: %v", tc.id, err)
		}
	}
}
