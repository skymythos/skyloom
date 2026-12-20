package gateway

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
)

func TestCredentialRevisionRejectsStaleProjectionAndMissingKeys(t *testing.T) {
	s, _, _ := fixture(t)
	q := binding()
	q.CredentialRevisions = map[string]uint64{"artifact.API_KEY": 1}
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	q.Source.Headers["X-Api-Key"] = "new-secret"
	q.CredentialRevisions["artifact.API_KEY"] = 2
	if _, err := s.Prepare(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	for _, revisions := range []map[string]uint64{nil, {}, {"artifact.API_KEY": 1}} {
		stale := binding()
		stale.CredentialRevisions = revisions
		if _, err := s.Prepare(t.Context(), stale); !errors.Is(err, storage.ErrConflict) {
			t.Fatal("old task overwrote current credential", err)
		}
	}
	c, _, err := s.load(t.Context(), p.ConnectionID)
	if err != nil || c.Binding.Source.Headers["X-Api-Key"] != "new-secret" {
		t.Fatal("stale projection changed binding", err)
	}
	q.Purpose = "work-report:lark"
	q.Source.URL = "http://report.test/mcp"
	report, err := s.Prepare(t.Context(), q)
	if err != nil || report.ConnectionID == p.ConnectionID {
		t.Fatal("execution variants collided", err)
	}
}

func TestCredentialRevisionValidation(t *testing.T) {
	for _, revisions := range []map[string]uint64{{"": 1}, {"key": 0}, {"bad\nkey": 1}} {
		if validateCredentialRevisions(revisions) == nil {
			t.Fatal("invalid revision accepted")
		}
	}
	if validateCredentialRevisions(nil) != nil || !credentialsCurrent(nil, nil) {
		t.Fatal("unversioned compatibility broken")
	}
}
