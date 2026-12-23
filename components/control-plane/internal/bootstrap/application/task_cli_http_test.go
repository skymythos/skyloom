package application

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	cliapi "github.com/SkyMythos-ai/fusion-harness/libraries/im/larkcli"
)

type cliTaskAuthorizer struct {
	revoked  atomic.Bool
	personal bool
}

func (a *cliTaskAuthorizer) AuthorizeTaskCLI(_ context.Context, bearer string, scope runnerv1.TaskCLIRequest) (iam.Principal, string, error) {
	if a.revoked.Load() || bearer != "parent" || scope.WorkspaceID != "ws" {
		return iam.Principal{}, "", enterprise.ErrForbidden
	}
	selected := "cli-connection"
	if a.personal {
		selected = ""
	}
	return iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}, Memberships: []iam.Membership{{WorkspaceID: "ws", OrganizationID: "org"}}}, selected, nil
}

type taskCLIUpstream struct{ calls atomic.Int32 }

func (c *taskCLIUpstream) Do(_ context.Context, _ cliapi.Access, _ *http.Request) (cliapi.Response, error) {
	c.calls.Add(1)
	return cliapi.Response{Status: 200, Body: []byte("private-document-marker")}, nil
}

func TestTaskCLIHandlerRechecksExecutionBeforeEachRead(t *testing.T) {
	t.Parallel()
	var registry *clibroker.Registry
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { registry.ServeHTTP(w, r) }))
	defer broker.Close()
	var err error
	registry, err = clibroker.New(broker.URL)
	if err != nil {
		t.Fatal(err)
	}
	auth, upstream := &cliTaskAuthorizer{personal: true}, &taskCLIUpstream{}
	handler := taskCLIHandler{lifetime: t.Context(), tasks: auth, resolver: &larkcli.Resolver{Connector: &managedCLIGrants{}, Registry: registry, Client: upstream}}
	body := `{"workspaceId":"ws","taskId":"task","workNodeId":"read","attempt":1,"runtimeGeneration":2,"executionGeneration":3}`
	dispatch := func(raw string, bearer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/internal/task-cli", strings.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	response := dispatch(body, "parent")
	var rows []agentbot.LarkCLIConnection
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &rows) != nil || len(rows) != 1 || rows[0].ID != "cli-connection" {
		t.Fatalf("dispatch failed: %d", response.Code)
	}
	if strings.Contains(response.Body.String(), "upstream-uat") || strings.Contains(response.Body.String(), "parent") {
		t.Fatal("parent or provider credential escaped")
	}
	read := func() int {
		r, _ := http.NewRequest(http.MethodGet, rows[0].URL+"/open-apis/docx/v1/documents/doc", nil)
		r.Header.Set("Authorization", "Bearer "+rows[0].Token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	if read() != 200 || upstream.calls.Load() != 1 {
		t.Fatal("authorized read failed")
	}
	auth.revoked.Store(true)
	if read() != 403 || upstream.calls.Load() != 1 {
		t.Fatal("revoked execution reached provider")
	}
	if dispatch(body, "parent").Code != 403 {
		t.Fatal("revoked execution acquired new lease")
	}
	for _, raw := range []string{strings.Replace(body, `"attempt":1`, `"attempt":0`, 1), body + `{}`, `{"unknown":true}`, strings.Repeat("x", 8193)} {
		if dispatch(raw, "parent").Code != 400 {
			t.Fatal("malformed request accepted")
		}
	}
	if dispatch(body, "").Code != 400 {
		t.Fatal("missing parent identity accepted")
	}
}

func TestPersonalTaskCLIWithoutConfiguredProvider(t *testing.T) {
	t.Parallel()
	for _, personal := range []bool{true, false} {
		h := taskCLIHandler{lifetime: t.Context(), tasks: &cliTaskAuthorizer{personal: personal}}
		r := httptest.NewRequest(http.MethodPost, "/internal/task-cli", strings.NewReader(`{"workspaceId":"ws","taskId":"task","workNodeId":"read","attempt":1,"runtimeGeneration":1,"executionGeneration":1}`))
		r.Header.Set("Authorization", "Bearer parent")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if personal && (w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]") {
			t.Fatal(w.Code, w.Body.String())
		}
		if !personal && w.Code != 403 {
			t.Fatal("legacy binding silently fell back", w.Code)
		}
	}
}
