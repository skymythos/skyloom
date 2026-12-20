package trackerconnectorhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// fakeTrackerConnector 是 HTTP 端口的内存实现，记录收到的参数以便断言
// transport 没有篡改请求语义。
type fakeTrackerConnector struct {
	available         []trackerconnector.AvailableConnector
	statuses          []trackerconnector.CredentialStatus
	connectors        []trackerconnector.Connector
	issue             trackerconnector.RemoteIssue
	statusConnectorID string
	issueConnectorID  string
	issueURI          string
	saved             trackerconnector.SaveRequest
	setInput          trackerconnector.SetCredentialRequest
	deleteInput       trackerconnector.DeleteCredentialRequest
	listErr           error
	statusErr         error
	setErr            error
	deleteErr         error
	issueErr          error
	adminErr          error
	saveErr           error

	// OAuth（P5b）：输入记录与可注入错误，供 transport 语义断言。
	begin                trackerconnector.AuthorizationBegin
	beginInput           [3]string // connectorID, workspaceID, returnTo
	callback             trackerconnector.OAuthCallbackResult
	callbackState        string
	callbackCode         string
	grantStatus          trackerconnector.OAuthGrantStatus
	configStatus         trackerconnector.OAuthConfigStatus
	revokedRevision      uint64
	revokedConnector     string
	revokedWorkspace     string
	oauthErr             error
	callbackErr          error
	configErr            error
	grantErr             error
	revokeErr            error
	configSaved          trackerconnector.SaveOAuthConfigRequest
	configConnectorID    string
	issueWorkspaceInput  [3]string // connectorID, workspaceID, uri
	issueWorkspaceCalled bool
}

func (f *fakeTrackerConnector) ListAvailable(context.Context) ([]trackerconnector.AvailableConnector, error) {
	return f.available, f.listErr
}

func (f *fakeTrackerConnector) StatusCurrent(_ context.Context, connectorID string) ([]trackerconnector.CredentialStatus, error) {
	f.statusConnectorID = connectorID
	return f.statuses, f.statusErr
}

func (f *fakeTrackerConnector) SetCurrent(_ context.Context, input trackerconnector.SetCredentialRequest) (trackerconnector.CredentialStatus, error) {
	f.setInput = input
	return trackerconnector.CredentialStatus{ConnectorID: input.ConnectorID, Configured: true, Revision: input.ExpectedRevision + 1}, f.setErr
}

func (f *fakeTrackerConnector) DeleteCurrent(_ context.Context, input trackerconnector.DeleteCredentialRequest) (trackerconnector.CredentialStatus, error) {
	f.deleteInput = input
	return trackerconnector.CredentialStatus{ConnectorID: input.ConnectorID, Revision: input.ExpectedRevision + 1}, f.deleteErr
}

func (f *fakeTrackerConnector) GetRemoteIssue(_ context.Context, connectorID, issueURL string) (trackerconnector.RemoteIssue, error) {
	f.issueConnectorID, f.issueURI = connectorID, issueURL
	return f.issue, f.issueErr
}

func (f *fakeTrackerConnector) ListAdmin(context.Context) ([]trackerconnector.Connector, error) {
	return f.connectors, f.adminErr
}

func (f *fakeTrackerConnector) Save(_ context.Context, input trackerconnector.SaveRequest) (trackerconnector.Connector, error) {
	f.saved = input
	return input.Connector, f.saveErr
}

type envelope struct {
	Code  string          `json:"code"`
	Info  string          `json:"info"`
	Data  json.RawMessage `json:"data"`
	Total *int            `json:"total"`
}

func memberPrincipal() iam.Principal { return iam.Principal{SubjectID: "member"} }

func adminPrincipal() iam.Principal {
	return iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
}

func serve(t *testing.T, handler http.Handler, method, target, body string, principal iam.Principal) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if principal.SubjectID != "" {
		request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func decodeEnvelope(t *testing.T, recorder *httptest.ResponseRecorder) envelope {
	t.Helper()
	var value envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode envelope %q: %v", recorder.Body.String(), err)
	}
	return value
}

func requireEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) envelope {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, status, recorder.Body.String())
	}
	value := decodeEnvelope(t, recorder)
	if value.Code != code {
		t.Fatalf("code = %q, want %q; body=%s", value.Code, code, recorder.Body.String())
	}
	return value
}

func sampleFake() *fakeTrackerConnector {
	return &fakeTrackerConnector{
		available:  []trackerconnector.AvailableConnector{{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.app", APIBaseURL: "https://api.linear.app/graphql", Enabled: true, Revision: 1}},
		statuses:   []trackerconnector.CredentialStatus{{ConnectorID: "linear", Configured: true, Revision: 2}},
		connectors: []trackerconnector.Connector{{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, Enabled: true, Revision: 1}},
		issue: trackerconnector.RemoteIssue{
			ConnectorID: "linear", Provider: trackerconnector.ProviderLinear, Repository: "ENG", Key: "ENG-123",
			Title: "Fix login", WebURL: "https://linear.app/acme/issue/ENG-123", State: "In Progress",
		},
	}
}

func TestTrackerConnectorRouteInventory(t *testing.T) {
	handler := New(Config{Connectors: sampleFake()})
	want := map[string]string{
		availablePath: http.MethodGet, statusPath: http.MethodGet, setPath: http.MethodPost,
		deletePath: http.MethodPost, issuePath: http.MethodGet, adminListPath: http.MethodGet, adminSavePath: http.MethodPost,
		oauthBeginPath: http.MethodPost, oauthStatusPath: http.MethodGet, oauthRefreshPath: http.MethodPost, oauthRevokePath: http.MethodPost,
		adminOAuthConfigPath: http.MethodGet, adminOAuthConfigSavePath: http.MethodPost,
	}
	paths := handler.Paths()
	if len(paths) != len(want) {
		t.Fatalf("paths = %v", paths)
	}
	for _, path := range paths {
		if _, ok := want[path]; !ok {
			t.Fatalf("unexpected path %q", path)
		}
		wrong := http.MethodGet
		if want[path] == http.MethodGet {
			wrong = http.MethodPost
		}
		recorder := serve(t, handler, wrong, path, "", adminPrincipal())
		if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != want[path] {
			t.Fatalf("%s %s = %d Allow=%q", wrong, path, recorder.Code, recorder.Header().Get("Allow"))
		}
	}
	requireEnvelope(t, serve(t, handler, http.MethodGet, "/api/v1/tracker-connectors/missing", "", adminPrincipal()), http.StatusNotFound, "request.not_found")
}

func TestTrackerConnectorMemberCatalogAndCredentialStatus(t *testing.T) {
	fake := sampleFake()
	handler := New(Config{Connectors: fake})
	requireEnvelope(t, serve(t, handler, http.MethodGet, availablePath, "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	recorder := serve(t, handler, http.MethodGet, availablePath, "", memberPrincipal())
	body := requireEnvelope(t, recorder, http.StatusOK, "ok")
	if body.Total == nil || *body.Total != 1 {
		t.Fatalf("total = %#v", body.Total)
	}
	if strings.Contains(recorder.Body.String(), "token") {
		t.Fatalf("catalog leaked credential fields: %s", recorder.Body.String())
	}

	requireEnvelope(t, serve(t, handler, http.MethodGet, statusPath+"?connectorId=linear&size=1", "", memberPrincipal()), http.StatusBadRequest, "http.invalid_request")
	requireEnvelope(t, serve(t, handler, http.MethodGet, statusPath, "", memberPrincipal()), http.StatusOK, "ok")
	if fake.statusConnectorID != "" {
		t.Fatalf("status filter = %q", fake.statusConnectorID)
	}
	requireEnvelope(t, serve(t, handler, http.MethodGet, statusPath+"?connectorId=linear", "", memberPrincipal()), http.StatusOK, "ok")
	if fake.statusConnectorID != "linear" {
		t.Fatalf("status filter = %q", fake.statusConnectorID)
	}
	fake.statusErr = trackerconnector.ErrNotFound
	requireEnvelope(t, serve(t, handler, http.MethodGet, statusPath+"?connectorId=missing", "", memberPrincipal()), http.StatusNotFound, "tracker_connector.not_found")
}

func TestTrackerConnectorCredentialSetAndDelete(t *testing.T) {
	fake := sampleFake()
	handler := New(Config{Connectors: fake})
	requireEnvelope(t, serve(t, handler, http.MethodPost, setPath, `{}`, iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	requireEnvelope(t, serve(t, handler, http.MethodPost, setPath, `{"connectorId":"linear","token":"super-secret","expectedRevision":1,"unknown":true}`, memberPrincipal()), http.StatusBadRequest, "http.invalid_request")
	recorder := serve(t, handler, http.MethodPost, setPath, `{"connectorId":"linear","token":"super-secret","expectedRevision":1}`, memberPrincipal())
	body := requireEnvelope(t, recorder, http.StatusOK, "ok")
	if strings.Contains(recorder.Body.String(), "super-secret") || strings.Contains(recorder.Body.String(), "bound-v1.") {
		t.Fatalf("credential response leaked secret material: %s", recorder.Body.String())
	}
	if fake.setInput.ConnectorID != "linear" || fake.setInput.Token != "super-secret" || fake.setInput.ExpectedRevision != 1 {
		t.Fatalf("SetCurrent input = %#v", fake.setInput)
	}
	if body.Data == nil {
		t.Fatal("credential status projection is empty")
	}

	fake.setErr = trackerconnector.ErrRevisionConflict
	requireEnvelope(t, serve(t, handler, http.MethodPost, setPath, `{"connectorId":"linear","token":"t","expectedRevision":1}`, memberPrincipal()), http.StatusConflict, "tracker_connector.revision_conflict")
	fake.setErr = trackerconnector.ErrSecretUnavailable
	requireEnvelope(t, serve(t, handler, http.MethodPost, setPath, `{"connectorId":"linear","token":"t","expectedRevision":1}`, memberPrincipal()), http.StatusPreconditionFailed, "tracker_connector.credential_unavailable")
	fake.setErr = nil

	requireEnvelope(t, serve(t, handler, http.MethodPost, deletePath, `{"connectorId":"linear","expectedRevision":0}`, memberPrincipal()), http.StatusOK, "ok")
	if fake.deleteInput.ConnectorID != "linear" || fake.deleteInput.ExpectedRevision != 0 {
		t.Fatalf("DeleteCurrent input = %#v", fake.deleteInput)
	}
	fake.deleteErr = trackerconnector.ErrRevisionConflict
	requireEnvelope(t, serve(t, handler, http.MethodPost, deletePath, `{"connectorId":"linear","expectedRevision":1}`, memberPrincipal()), http.StatusConflict, "tracker_connector.revision_conflict")
}

func TestTrackerConnectorIssueContractAndErrors(t *testing.T) {
	handler := New(Config{Connectors: sampleFake()})
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+"?connectorId=linear", "", memberPrincipal()), http.StatusBadRequest, "http.invalid_request")
	requireEnvelope(t, serve(t, handler, http.MethodGet, issuePath+"?connectorId=linear&uri=https%3A%2F%2Fevil.example%2F1", "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	recorder := serve(t, handler, http.MethodGet, issuePath+"?connectorId=linear&uri=https%3A%2F%2Flinear.app%2Facme%2Fissue%2FENG-123", "", memberPrincipal())
	body := requireEnvelope(t, recorder, http.StatusOK, "ok")
	var data map[string]any
	if err := json.Unmarshal(body.Data, &data); err != nil {
		t.Fatal(err)
	}
	wantKeys := []string{"connectorId", "key", "provider", "repository", "state", "title", "webUrl"}
	if got := sortedKeys(data); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("issue data keys = %v, want %v", got, wantKeys)
	}
	if data["key"] != "ENG-123" || data["provider"] != "linear" || data["repository"] != "ENG" {
		t.Fatalf("issue data = %#v", data)
	}
	fake := sampleFake()
	failures := []struct {
		err    error
		status int
		code   string
	}{
		{trackerconnector.ErrInvalid, http.StatusBadRequest, "http.invalid_request"},
		{trackerconnector.ErrNotFound, http.StatusNotFound, "tracker_connector.not_found"},
		{trackerconnector.ErrRemoteIssueNotFound, http.StatusNotFound, "tracker_connector.remote_issue_not_found"},
		{trackerconnector.ErrSecretUnavailable, http.StatusPreconditionFailed, "tracker_connector.credential_unavailable"},
		{trackerconnector.ErrRemoteUnauthorized, http.StatusUnauthorized, "tracker_connector.remote_unauthorized"},
		{trackerconnector.ErrRemoteUnavailable, http.StatusBadGateway, "tracker_connector.remote_unavailable"},
		{errors.New("unexpected"), http.StatusInternalServerError, "tracker_connector.operation_failed"},
	}
	for _, failure := range failures {
		fake.issueErr = failure.err
		recorder := serve(t, New(Config{Connectors: fake}), http.MethodGet, issuePath+"?connectorId=linear&uri=https%3A%2F%2Flinear.app%2Facme%2Fissue%2FENG-1", "", memberPrincipal())
		requireEnvelope(t, recorder, failure.status, failure.code)
	}
}

func TestTrackerConnectorAdminEndpoints(t *testing.T) {
	fake := sampleFake()
	handler := New(Config{Connectors: fake})
	requireEnvelope(t, serve(t, handler, http.MethodGet, adminListPath, "", memberPrincipal()), http.StatusForbidden, "auth.forbidden")
	requireEnvelope(t, serve(t, handler, http.MethodGet, adminListPath, "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	body := requireEnvelope(t, serve(t, handler, http.MethodGet, adminListPath, "", adminPrincipal()), http.StatusOK, "ok")
	if body.Total == nil || *body.Total != 1 {
		t.Fatalf("admin total = %#v", body.Total)
	}

	save := `{"connector":{"id":"linear","name":"Linear","provider":"linear","baseUrl":"https://linear.app","apiBaseUrl":"https://api.linear.app/graphql","enabled":true},"expectedRevision":0}`
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminSavePath, save, memberPrincipal()), http.StatusForbidden, "auth.forbidden")
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminSavePath, save, adminPrincipal()), http.StatusCreated, "ok")
	if fake.saved.Connector.ID != "linear" || fake.saved.ExpectedRevision != 0 {
		t.Fatalf("save input = %#v", fake.saved)
	}
	update := strings.Replace(save, `"expectedRevision":0`, `"expectedRevision":1`, 1)
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminSavePath, update, adminPrincipal()), http.StatusOK, "ok")
	fake.saveErr = trackerconnector.ErrRevisionConflict
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminSavePath, update, adminPrincipal()), http.StatusConflict, "tracker_connector.revision_conflict")
	requireEnvelope(t, serve(t, handler, http.MethodPost, adminSavePath, save+"x", adminPrincipal()), http.StatusBadRequest, "http.invalid_request")
}

func TestTrackerConnectorNilServiceReturns503(t *testing.T) {
	handler := New(Config{})
	for _, path := range handler.Paths() {
		principal := adminPrincipal()
		if path == availablePath || path == statusPath || path == setPath || path == deletePath || path == issuePath {
			principal = memberPrincipal()
		}
		recorder := serve(t, handler, operationMethods[path], path, "", principal)
		requireEnvelope(t, recorder, http.StatusServiceUnavailable, "tracker_connector.unavailable")
	}
}

func sortedKeys(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
