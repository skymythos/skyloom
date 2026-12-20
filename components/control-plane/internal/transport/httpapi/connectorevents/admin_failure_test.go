package connectorevents

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
)

func TestAdminFailures(t *testing.T) {
	goodStore := &memorySettings{values: map[string]agentsservice.ConnectorWebhookSettings{}}
	goodLookup := defaultLookup()
	evidence := &fakeEvidence{}
	valid := `{"connectorId":"github-com","enabled":true,"expectedRevision":0}`
	configs := map[string]struct {
		config Config
		status int
	}{
		"missing lookup":    {Config{Settings: goodStore, Evidence: evidence}, 503},
		"missing settings":  {Config{Connectors: goodLookup, Evidence: evidence}, 503},
		"lookup failure":    {Config{Connectors: fakeLookup{err: errors.New("unavailable")}, Settings: goodStore, Evidence: evidence}, 503},
		"unknown connector": {Config{Connectors: fakeLookup{}, Settings: goodStore, Evidence: evidence}, 404},
		"settings failure":  {Config{Connectors: goodLookup, Settings: &memorySettings{err: errors.New("unavailable")}, Evidence: evidence}, 503},
	}
	for name, tc := range configs {
		t.Run(name, func(t *testing.T) {
			h := New(tc.config)
			for _, got := range []*httptest.ResponseRecorder{serveAPI(t, h, platformOperator(), http.MethodGet, PathPrefix+"admin-get?connectorId=github-com"), postAdmin(h, platformOperator(), valid)} {
				if got.Code != tc.status {
					t.Fatalf("status %d want %d: %s", got.Code, tc.status, got.Body.String())
				}
			}
		})
	}
	invalidStore := New(Config{Connectors: goodLookup, Settings: &memorySettings{err: agentsservice.ErrInvalid}, Evidence: evidence})
	if got := postAdmin(invalidStore, platformOperator(), `{"connectorId":"github-com","enabled":true,"expectedRevision":9223372036854775807}`); got.Code != 400 {
		t.Fatalf("invalid revision: %d %s", got.Code, got.Body.String())
	}
	missingEvidence := New(Config{Connectors: goodLookup, Settings: goodStore})
	if got := serveAPI(t, missingEvidence, platformOperator(), http.MethodGet, PathPrefix+"admin-get?connectorId=github-com"); got.Code != 503 {
		t.Fatalf("missing evidence: %d", got.Code)
	}
	h := New(Config{Connectors: goodLookup, Settings: goodStore, Evidence: &fakeEvidence{err: errors.New("evidence failure")}, RootSecret: testRootSecret})
	if got := serveAPI(t, h, platformOperator(), http.MethodGet, PathPrefix+"admin-get?connectorId=github-com"); got.Code != 503 {
		t.Fatalf("evidence failure: %d", got.Code)
	}
}

func TestAdminInvalidRequestsAndPermissions(t *testing.T) {
	h := New(Config{})
	for _, target := range []string{PathPrefix + "admin-get", PathPrefix + "admin-get?connectorId=bad%20id", PathPrefix + "admin-get?connectorId=github-com&extra=x"} {
		if got := serveAPI(t, h, platformOperator(), http.MethodGet, target); got.Code != 400 {
			t.Fatalf("%s: %d", target, got.Code)
		}
	}
	for _, body := range []string{`{}`, `{"connectorId":"github-com","enabled":true}`, `{"connectorId":"github-com","expectedRevision":0}`, `{"connectorId":"bad id","enabled":true,"expectedRevision":0}`, `{broken`} {
		if got := postAdmin(h, platformOperator(), body); got.Code != 400 {
			t.Fatalf("%s: %d", body, got.Code)
		}
	}
	if got := postAdmin(h, workspaceAdmin(), `{}`); got.Code != 403 {
		t.Fatalf("save permission: %d", got.Code)
	}
	if got := serveAPI(t, h, workspaceAdmin(), http.MethodGet, PathPrefix+"service"); got.Code != 403 {
		t.Fatalf("service permission: %d", got.Code)
	}
}
