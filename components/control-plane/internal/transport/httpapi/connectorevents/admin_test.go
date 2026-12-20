package connectorevents

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type memorySettings struct {
	values map[string]agentsservice.ConnectorWebhookSettings
	err    error
}

func (s *memorySettings) WebhookSettings(_ context.Context, id string) (agentsservice.ConnectorWebhookSettings, error) {
	if s.err != nil {
		return agentsservice.ConnectorWebhookSettings{}, s.err
	}
	v := s.values[id]
	v.ConnectorID = id
	return v, nil
}
func (s *memorySettings) SaveWebhookSettings(ctx context.Context, id string, enabled bool, expected uint64) (agentsservice.ConnectorWebhookSettings, error) {
	v, err := s.WebhookSettings(ctx, id)
	if err != nil {
		return v, err
	}
	if v.Revision != expected {
		return v, agentsservice.ErrConflict
	}
	v.Enabled = enabled
	v.Revision++
	s.values[id] = v
	return v, nil
}
func postAdmin(h *Handler, p iam.Principal, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, PathPrefix+"admin-save", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestAdminSettings(t *testing.T) {
	store := &memorySettings{values: map[string]agentsservice.ConnectorWebhookSettings{}}
	lookup := fakeLookup{connectors: map[string]string{"github-com": "github", "unsupported": "gitlab"}, disabled: map[string]bool{"github-com": true}}
	h := New(Config{Connectors: lookup, Settings: store, Evidence: &fakeEvidence{}, RootSecret: testRootSecret, PublicBaseURL: "https://example.test"})
	target := PathPrefix + "admin-get?connectorId=github-com"
	if got := serveAPI(t, h, workspaceAdmin(), http.MethodGet, target); got.Code != 403 {
		t.Fatalf("workspace admin: %d", got.Code)
	}
	got := serveAPI(t, h, platformOperator(), http.MethodGet, target)
	data := envelopeData(t, got)
	if got.Code != 200 || data["reason"] != "disabled" || data["secret"] == nil || data["revision"] != float64(0) {
		t.Fatalf("initial: %d %v", got.Code, data)
	}
	got = postAdmin(h, platformOperator(), `{"connectorId":"github-com","enabled":false,"expectedRevision":0}`)
	if got.Code != 200 || envelopeData(t, got)["revision"] != float64(1) {
		t.Fatalf("save: %d %s", got.Code, got.Body)
	}
	if got = postAdmin(h, platformOperator(), `{"connectorId":"github-com","enabled":true,"expectedRevision":0}`); got.Code != 409 {
		t.Fatalf("stale: %d", got.Code)
	}
	if got = postAdmin(h, platformOperator(), `{"connectorId":"unsupported","enabled":true,"expectedRevision":0}`); got.Code != 400 {
		t.Fatalf("unsupported: %d", got.Code)
	}
	got = serveAPI(t, h, platformOperator(), http.MethodGet, PathPrefix+"admin-get?connectorId=unsupported")
	if got.Code != 200 || envelopeData(t, got)["reason"] != "unsupported" {
		t.Fatalf("unsupported read: %d %s", got.Code, got.Body)
	}
	store.err = errors.New("storage failure")
	if got = serveAPI(t, h, platformOperator(), http.MethodGet, target); got.Code != 503 {
		t.Fatalf("storage failure: %d", got.Code)
	}
}
