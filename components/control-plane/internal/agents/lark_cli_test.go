package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	enterprise "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise/larkcli"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	cliapi "github.com/SkyMythos-ai/fusion-harness/libraries/im/larkcli"
)

type automationCLIGrants struct {
	revoked atomic.Bool
	none    bool
}

func (g *automationCLIGrants) ListLarkCLIConnections(_ context.Context, p enterprise.Principal, ws string) ([]enterprise.LarkCLIConnection, error) {
	if p.SubjectID != "member" || ws != "w" {
		return nil, enterprise.ErrForbidden
	}
	if g.none {
		return nil, nil
	}
	return []enterprise.LarkCLIConnection{
		{ID: "selected", Provider: "lark", AppID: "app", ExternalSubject: "owner", ExternalTenantID: "tenant", Ready: true},
		{ID: "unselected", Provider: "lark", AppID: "other-app", ExternalSubject: "owner", ExternalTenantID: "other-tenant", Ready: true},
	}, nil
}

func (g *automationCLIGrants) WithLarkCLICredential(_ context.Context, p enterprise.Principal, q enterprise.LarkCLIRequest, use func(enterprise.LarkCLIAccess) error) error {
	if p.SubjectID != "member" || q.WorkspaceID != "w" || (q.ConnectionID != "selected" && q.ConnectionID != "unselected") || g.revoked.Load() {
		return enterprise.ErrForbidden
	}
	return use(enterprise.LarkCLIAccess{Provider: "lark", UserAccessToken: "provider-uat-stays-private"})
}

type automationCLIUpstream struct{ calls atomic.Int32 }

func (c *automationCLIUpstream) Do(_ context.Context, access cliapi.Access, _ *http.Request) (cliapi.Response, error) {
	c.calls.Add(1)
	if access.Token != "provider-uat-stays-private" {
		return cliapi.Response{}, enterprise.ErrForbidden
	}
	return cliapi.Response{Status: 200, Header: http.Header{}, Body: []byte("document-marker")}, nil
}

func automationCLIFixture(t *testing.T, selected string) (*Service, automation.Run, automation.ExecuteRequest, *automationCLIGrants, *automationCLIUpstream) {
	t.Helper()
	s, store, _, _ := credentialFixture(t)
	store.definition.Graph.WorkNodes[0].LarkConnectionID = selected
	var err error
	store.revision, err = automation.Freeze(store.definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := invokeFixture(t, s)
	request, err := s.executionRequest(t.Context(), &run, store.revision)
	if err != nil {
		t.Fatal(err)
	}
	var registry *clibroker.Registry
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { registry.ServeHTTP(w, r) }))
	t.Cleanup(server.Close)
	registry, err = clibroker.New(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	grants, upstream := &automationCLIGrants{}, &automationCLIUpstream{}
	s.LarkCLI = &larkcli.Resolver{Connector: grants, Registry: registry, Client: upstream}
	s.LarkCLILifetime = t.Context()
	return s, run, request, grants, upstream
}

func TestAutomationCLIUsesOnlySelectionAndRechecksRevocation(t *testing.T) {
	s, run, request, grants, upstream := automationCLIFixture(t, "selected")
	if err := s.prepareExecutionCLI(t.Context(), run, &request); err != nil {
		t.Fatal(err)
	}
	if len(request.Nodes) != 1 || len(request.Nodes[0].LarkCLI) != 1 || request.Nodes[0].LarkCLI[0].ID != "selected" {
		t.Fatal("unselected connection entered execution materials")
	}
	connection := request.Nodes[0].LarkCLI[0]
	read := func() (int, string) { return readAutomationCLI(t, connection.URL, connection.Token) }

	if status, body := read(); status != 200 || body != "document-marker" {
		t.Fatal("authorized execution could not read through the managed proxy")
	}
	grants.revoked.Store(true)
	if status, body := read(); status != 403 || strings.Contains(body, "document-marker") || upstream.calls.Load() != 1 {
		t.Fatal("revoked connection reached provider")
	}
	raw, _ := json.Marshal(request.WithoutTransientCredentials())
	if strings.Contains(string(raw), connection.Token) || strings.Contains(string(raw), "provider-uat-stays-private") {
		t.Fatal("CLI credentials entered persistent request material")
	}
}

func TestAutomationCLIRechecksCurrentExecutorAndAllowsUnconfiguredCLI(t *testing.T) {
	s, run, request, _, _ := automationCLIFixture(t, "selected")
	s.Principals = func(context.Context, string) (iam.Principal, error) {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	if err := s.prepareExecutionCLI(t.Context(), run, &request); err == nil {
		t.Fatal("revoked executor acquired CLI connection")
	}
	s.LarkCLI = nil
	if err := s.prepareExecutionCLI(t.Context(), run, &request); !errors.Is(err, ErrUnavailable) {
		t.Fatal("legacy selection ignored missing CLI configuration", err)
	}
	request.Revision.Definition.Graph.WorkNodes[0].LarkConnectionID = ""
	if err := s.prepareExecutionCLI(t.Context(), run, &request); err != nil || len(request.Nodes) != 0 {
		t.Fatal("ordinary node resolved global personal CLI credentials")
	}
}

// 新流程不记录个人账号：从执行者的个人授权发现连接，仍按当前身份复验。
func TestAutomationCLIUsesExecutorPersonalConnections(t *testing.T) {
	s, run, request, grants, _ := automationCLIFixture(t, "")
	if err := s.prepareExecutionCLI(t.Context(), run, &request); err != nil {
		t.Fatal(err)
	}
	if len(request.Nodes) != 1 || len(request.Nodes[0].LarkCLI) != 2 {
		t.Fatal("personal grants were not made available to the node")
	}
	ids := map[string]bool{}
	for _, connection := range request.Nodes[0].LarkCLI {
		ids[connection.ID] = true
		if connection.Token == "" || connection.URL == "" {
			t.Fatal("incomplete execution lease")
		}
	}
	if !ids["selected"] || !ids["unselected"] {
		t.Fatal("personal grant set changed", ids)
	}
	for _, connection := range request.Nodes[0].LarkCLI {
		if status, body := readAutomationCLI(t, connection.URL, connection.Token); status != 200 || body != "document-marker" {
			t.Fatal("personal connection could not access its authorized provider")
		}
	}
	grants.revoked.Store(true)
	connection := request.Nodes[0].LarkCLI[0]
	if status, _ := readAutomationCLI(t, connection.URL, connection.Token); status != 403 {
		t.Fatal("revoked personal grant remained usable")
	}
	otherRun, otherRequest := run, request
	otherRun.RunAs, otherRequest.Nodes = "another-user", nil
	if err := s.prepareExecutionCLI(t.Context(), otherRun, &otherRequest); err == nil || len(otherRequest.Nodes) != 0 {
		t.Fatal("another user inherited the executor's personal grants")
	}
	s.Principals = func(context.Context, string) (iam.Principal, error) {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	request.Nodes = nil
	if err := s.prepareExecutionCLI(t.Context(), run, &request); err == nil || len(request.Nodes) != 0 {
		t.Fatal("revoked executor acquired personal grants")
	}
}

func TestAutomationCLIWithoutPersonalGrantsHasNoMaterials(t *testing.T) {
	s, run, request, grants, _ := automationCLIFixture(t, "")
	grants.none = true
	if err := s.prepareExecutionCLI(t.Context(), run, &request); err != nil || len(request.Nodes) != 0 {
		t.Fatal("unconnected user cannot run ordinary Automation", err)
	}
	legacy, legacyRun, legacyRequest, legacyGrants, _ := automationCLIFixture(t, "selected")
	legacyGrants.none = true
	if err := legacy.prepareExecutionCLI(t.Context(), legacyRun, &legacyRequest); err == nil {
		t.Fatal("legacy explicit selection silently fell back")
	}
}

func readAutomationCLI(t *testing.T, url, token string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url+"/open-apis/docx/v1/documents/doc", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}
