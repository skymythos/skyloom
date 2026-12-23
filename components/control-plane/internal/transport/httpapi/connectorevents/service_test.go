package connectorevents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/webhookconfig"
	"github.com/jackc/pgx/v5/pgxpool"
)

func postService(h *Handler, p iam.Principal, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, PathPrefix+"service", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestServiceSettingsPersistAndUpdateAllConnectorURLs(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := webhookconfig.NewPostgresRepository(pool)
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	config := Config{ServiceSettings: repo, Connectors: defaultLookup(), Settings: &memorySettings{values: map[string]agentsservice.ConnectorWebhookSettings{}}, Evidence: &fakeEvidence{}, RootSecret: testRootSecret, ListenAddress: "127.0.0.1:8081", PublicBaseURL: "https://ignored.example"}
	writer, reader := New(config), New(config)
	initial := serveAPI(t, reader, platformOperator(), http.MethodGet, PathPrefix+"service")
	if data := envelopeData(t, initial); initial.Code != 200 || data["publicBaseUrl"] != "" || data["consolePublicBaseUrl"] != "" || data["revision"] != float64(0) {
		t.Fatalf("initial=%d %v", initial.Code, data)
	}
	for index, address := range []string{"https://first.example/", "https://second.example", ""} {
		body := fmtServiceBody(address, index)
		saved := postService(writer, platformOperator(), body)
		if data := envelopeData(t, saved); saved.Code != 200 || data["revision"] != float64(index+1) {
			t.Fatalf("save=%d %v", saved.Code, data)
		}
		base := strings.TrimRight(address, "/")
		for _, path := range []string{"admin-get?connectorId=github-com", "ingress?workspaceId=w&connectorId=github-com"} {
			got := serveAPI(t, reader, platformOperator(), http.MethodGet, PathPrefix+path)
			if data := envelopeData(t, got); got.Code != 200 || data["webhookUrl"] != base+"/hooks/connectors/github-com" {
				t.Fatalf("URL=%d %v", got.Code, data)
			}
		}
		loaded := serveAPI(t, reader, platformOperator(), http.MethodGet, PathPrefix+"service")
		if data := envelopeData(t, loaded); data["publicBaseUrl"] != base || data["consolePublicBaseUrl"] != "https://console.example" || data["listenAddress"] != "127.0.0.1:8081" {
			t.Fatal(data)
		}
	}
	for _, address := range []string{"https://hooks.example/path", "https://user:secret@hooks.example", "https://hooks.example?query=1"} {
		if got := postService(writer, platformOperator(), fmtServiceBody(address, 3)); got.Code != 400 {
			t.Fatalf("invalid URL %q=%d", address, got.Code)
		}
	}
	invalidConsole := postService(writer, platformOperator(), `{"publicBaseUrl":"https://changed.example","consolePublicBaseUrl":"https://invalid.example/path","expectedRevision":3}`)
	if invalidConsole.Code != 400 {
		t.Fatalf("invalid Console address=%d", invalidConsole.Code)
	}
	unchanged := envelopeData(t, serveAPI(t, reader, platformOperator(), http.MethodGet, PathPrefix+"service"))
	if unchanged["publicBaseUrl"] != "" || unchanged["consolePublicBaseUrl"] != "https://console.example" || unchanged["revision"] != float64(3) {
		t.Fatalf("invalid address partially updated settings: %v", unchanged)
	}
	if got := postService(writer, platformOperator(), `{"publicBaseUrl":"https://stale.example","consolePublicBaseUrl":"https://stale-console.example","expectedRevision":0}`); got.Code != 409 {
		t.Fatalf("CAS=%d", got.Code)
	}
}

func fmtServiceBody(address string, revision int) string {
	return fmt.Sprintf(`{"publicBaseUrl":%q,"consolePublicBaseUrl":"https://console.example","expectedRevision":%d}`, address, revision)
}

type failedServiceSettings struct{ err error }

func (f failedServiceSettings) Get(context.Context) (webhookconfig.Config, error) {
	return webhookconfig.Config{}, f.err
}
func (f failedServiceSettings) Save(context.Context, string, string, uint64) (webhookconfig.Config, error) {
	return webhookconfig.Config{}, f.err
}

func TestServiceSettingsAuthorizationAndFailures(t *testing.T) {
	for _, principal := range []iam.Principal{{}, workspaceAdmin()} {
		h := New(Config{})
		want := 403
		if principal.SubjectID == "" {
			want = 401
		}
		if got := postService(h, principal, `{}`); got.Code != want {
			t.Fatalf("write auth=%d want=%d", got.Code, want)
		}
		if got := serveAPI(t, h, principal, http.MethodGet, PathPrefix+"service"); got.Code != want {
			t.Fatalf("read auth=%d want=%d", got.Code, want)
		}
	}
	for _, body := range []string{`{}`, `{"publicBaseUrl":""}`, `{"expectedRevision":0}`, `{"publicBaseUrl":null,"expectedRevision":0}`, `{"publicBaseUrl":"","consolePublicBaseUrl":"","expectedRevision":-1}`, `{"publicBaseUrl":"","consolePublicBaseUrl":null,"expectedRevision":0}`, `{"publicBaseUrl":"","consolePublicBaseUrl":""}`, `{"publicBaseUrl":"","consolePublicBaseUrl":"","expectedRevision":0,"listenAddress":":9999"}`} {
		if got := postService(New(Config{}), platformOperator(), body); got.Code != 400 {
			t.Fatalf("%s=%d", body, got.Code)
		}
	}
	for _, test := range []struct {
		err    error
		status int
	}{{webhookconfig.ErrInvalid, 400}, {webhookconfig.ErrConflict, 409}, {errors.New("storage down"), 503}} {
		h := New(Config{ServiceSettings: failedServiceSettings{test.err}, Connectors: defaultLookup(), Settings: &memorySettings{values: map[string]agentsservice.ConnectorWebhookSettings{}}, Evidence: &fakeEvidence{}, PublicBaseURL: "https://stale.example"})
		if got := postService(h, platformOperator(), `{"publicBaseUrl":"https://hooks.example","consolePublicBaseUrl":"https://console.example","expectedRevision":0}`); got.Code != test.status {
			t.Fatalf("write=%d want=%d", got.Code, test.status)
		}
		for _, path := range []string{"service", "admin-get?connectorId=github-com", "ingress?workspaceId=w&connectorId=github-com"} {
			if got := serveAPI(t, h, platformOperator(), http.MethodGet, PathPrefix+path); got.Code != 503 {
				t.Fatalf("read %s=%d", path, got.Code)
			}
		}
	}
	if got := postService(New(Config{}), platformOperator(), `{"publicBaseUrl":"","consolePublicBaseUrl":"","expectedRevision":0}`); got.Code != 503 {
		t.Fatalf("missing store=%d", got.Code)
	}
}
