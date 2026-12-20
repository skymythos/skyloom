package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestMultipleWorkTargetsFreezeBranchesAndDetectAnyHeadChange(t *testing.T) {
	svc, head := multipleRepositoryService(t)
	def := automation.Definition{Repositories: []automation.Repository{{ConnectorID: "github", URL: "https://github.com/o/a", BaseBranch: "release/v1", Write: true}, {ConnectorID: "github", URL: "https://github.com/o/b", BaseBranch: "develop"}}}
	run := automation.Run{WorkspaceID: "w", RunAs: "member", Inputs: map[string]any{"request": "https://github.com/o/a/pull/7 修复"}}
	targets, err := svc.resolveWorkTargets(t.Context(), run, def)
	if err != nil || len(targets) != 2 {
		t.Fatal(targets, err)
	}
	if targets[0].Branch != "fix" || targets[1].Branch != "develop" || targets[1].SHA != *head || len(targets[0].Resources) != 2 {
		t.Fatal(targets)
	}
	run.Targets = targets
	if changed, err := svc.workTargetsChanged(t.Context(), run, def); changed || err != nil {
		t.Fatal(changed, err)
	}
	*head = strings.Repeat("d", 40)
	if changed, err := svc.workTargetsChanged(t.Context(), run, def); !changed || err != nil {
		t.Fatal(changed, err)
	}
	run.Inputs = map[string]any{}
	if targets, err := svc.resolveWorkTargets(t.Context(), run, def); err != nil || targets[0].Branch != "release/v1" {
		t.Fatal(targets, err)
	}
	run.Inputs["target"] = "https://github.com/foreign/repo/pull/7"
	if _, err := svc.resolveWorkTargets(t.Context(), run, def); !errors.Is(err, ErrInvalid) {
		t.Fatal("foreign target accepted", err)
	}
	def.Repositories[0].ConnectorID = "other"
	run.Inputs = nil
	if _, err := svc.resolveWorkTargets(t.Context(), run, def); !errors.Is(err, ErrForbidden) {
		t.Fatal("another connector credential used", err)
	}
}

func multipleRepositoryService(t *testing.T) (Service, *string) {
	t.Helper()
	head := strings.Repeat("b", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body any
		switch r.URL.Path {
		case "/repos/o/a":
			body = map[string]any{"id": 101, "default_branch": "main"}
		case "/repos/o/b":
			body = map[string]any{"id": 202, "default_branch": "main"}
		case "/repos/o/a/branches/release/v1":
			body = map[string]any{"commit": map[string]string{"sha": strings.Repeat("a", 40)}}
		case "/repos/o/b/branches/develop":
			body = map[string]any{"commit": map[string]string{"sha": head}}
		case "/repos/o/a/pulls/7":
			body = map[string]any{"state": "open", "head": map[string]any{"ref": "fix", "sha": strings.Repeat("c", 40), "repo": map[string]int{"id": 101}}}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(server.Close)
	endpoint, _ := url.Parse(server.URL)
	svc := Service{Principals: fixturePrincipals, gitHubHTTP: &http.Client{Transport: githubTestTransport{http.DefaultTransport, endpoint}}, GitCredentials: func(context.Context, iam.Principal) ([]agentbot.GitCredential, error) {
		return []agentbot.GitCredential{{ScopeURL: "https://github.com/", Identity: "github:1:2", Token: "test-token"}}, nil
	}}

	return svc, &head
}

func TestSavedRepositoriesAndTargetsSurviveDispatchSerialization(t *testing.T) {
	svc, _ := multipleRepositoryService(t)
	store := &memoryStore{}
	svc.Store, svc.Agents = store, fixtureHubAgents{}
	def := definition()
	def.Repositories = []automation.Repository{{ConnectorID: "github", URL: "https://github.com/o/a", BaseBranch: "release/v1", Write: true}, {ConnectorID: "github", URL: "https://github.com/o/b", BaseBranch: "develop", Write: true}}
	saved, err := svc.Save(t.Context(), principal(iam.WorkspaceMember), def, 0)
	if err != nil {
		t.Fatal(err)
	}
	run := automation.Run{WorkspaceID: "w", RunAs: "member", ID: "run", Status: "queued"}
	if err := svc.prepareWorkTarget(t.Context(), &run, saved); err != nil {
		t.Fatal(err)
	}
	if len(store.run.Resources) != 2 || store.run.Resources[0] != "github:101/*" || store.run.Resources[1] != "github:202/*" {
		t.Fatal(store.run)
	}
	request := executeRequest(store.run, automation.Revision{Definition: store.definition}, nil)
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var decoded automation.ExecuteRequest
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := automation.ValidateWorkTargets(decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Targets[1].Branch != "develop" || decoded.Revision.Definition.Repositories[0].ConnectorID != "github" {
		t.Fatal(decoded)
	}
}
