package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func discoveryTools(t *testing.T, f *discoveryFixture) []agentruntime.RuntimeTool {
	t.Helper()
	tools, _, err := f.worker.ResolveProjectToolsForTest(t.Context(), f.principal, f.lease.Turn)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

func discoveryCall(f *discoveryFixture, name string, raw json.RawMessage) agentruntime.RuntimeToolCall {
	return agentruntime.RuntimeToolCall{Name: name, WorkspaceID: f.run.WorkspaceID, TurnID: f.run.TurnID, Arguments: raw}
}

func TestProjectRepositoriesMatchActualCheckoutAndReportIncompleteEvidence(t *testing.T) {
	f := newDiscoveryFixture(t)
	tool := localTool(discoveryTools(t, f), "project_repositories__v1")
	for _, test := range []struct {
		query  string
		status string
		count  int
	}{{"", "list", 1}, {"easy-filebeat", "matched", 1}, {"EASY-FILEBEAT", "matched", 1}, {"repositories/easy-filebeat", "matched", 1}, {f.repo.project.RootPath + "/repositories/easy-filebeat", "matched", 1}, {"common-tools", "not_found", 0}, {f.repo.project.RootPath + "-other/repositories/easy-filebeat", "not_found", 0}} {
		raw, _ := json.Marshal(map[string]string{"projectId": "project-a", "query": test.query})
		output, err := tool.Execute(t.Context(), discoveryCall(f, "project_repositories__v1", raw))
		var result workspaceagent.ProjectRepositoryToolResult
		if err != nil || json.Unmarshal(output, &result) != nil || result.Status != test.status || len(result.Repositories) != test.count {
			t.Fatalf("%q -> %s, %v", test.query, output, err)
		}
	}
	f.workspace.list.Repositories = append(f.workspace.list.Repositories, conversationworkspace.Repository{Name: "easy-filebeat", Path: "nested/easy-filebeat"})
	output, err := tool.Execute(t.Context(), discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a","query":"easy-filebeat"}`)))
	if err != nil || !containsAll(string(output), `"status":"ambiguous"`, "nested/easy-filebeat") {
		t.Fatalf("duplicate checkout -> %s, %v", output, err)
	}
	for _, list := range []conversationworkspace.RepositoryList{{Truncated: true}, {CloneProgress: []conversationworkspace.RepositoryCloneProgress{{}}}} {
		f.workspace.list = list
		output, err = tool.Execute(t.Context(), discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a","query":"missing"}`)))
		if err != nil || !containsAll(string(output), `"status":"incomplete"`) {
			t.Fatalf("incomplete -> %s, %v", output, err)
		}
	}
}

func TestProjectRepositoriesRejectEscapingPathsAndUnavailableSources(t *testing.T) {
	f := newDiscoveryFixture(t)
	tool := localTool(discoveryTools(t, f), "project_repositories__v1")
	call := discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a"}`))
	for _, unsafe := range []string{"", ".", "..", "../foreign", "/absolute", "nested/../foreign", "nested\\foreign", "repo\x00bad"} {
		f.workspace.list.Repositories = []conversationworkspace.Repository{{Name: "repo", Path: unsafe}}
		if _, err := tool.Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("%q -> %v", unsafe, err)
		}
	}
	f.workspace.err = errors.New("workspace unavailable")
	if _, err := tool.Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("workspace failure -> %v", err)
	}
	call.Arguments = json.RawMessage(`{"projectId":"foreign"}`)
	if _, err := tool.Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("foreign project -> %v", err)
	}
}

func TestProjectRepositoriesKeepDetachedCheckoutVisibleButNotAssociated(t *testing.T) {
	f := newDiscoveryFixture(t)
	f.repo.project.DetachedRepositories = []string{"easy-filebeat"}
	tool := localTool(discoveryTools(t, f), "project_repositories__v1")
	output, err := tool.Execute(t.Context(), discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a","query":"easy-filebeat"}`)))
	if err != nil {
		t.Fatal(err)
	}
	var result workspaceagent.ProjectRepositoryToolResult
	if json.Unmarshal(output, &result) != nil || result.Status != "matched" || len(result.Repositories) != 1 || len(result.DetachedRepositories) != 1 || result.DetachedRepositories[0] != result.Repositories[0].Path {
		t.Fatalf("detached checkout hidden or selectable: %s", output)
	}
	var value any
	_ = json.Unmarshal(output, &value)
	if !tool.ValidateOutput(value) {
		t.Fatalf("detached output violates schema: %s", output)
	}
	f.repo.project.DetachedRepositories = []string{"../other-project"}
	if _, err = tool.Execute(t.Context(), discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a"}`))); err == nil {
		t.Fatal("unsafe detached path accepted")
	}
}

func TestProjectDiscoveryRejectsMalformedOrForeignAuthorityResponses(t *testing.T) {
	f := newDiscoveryFixture(t)
	tools := discoveryTools(t, f)
	f.repo.response = map[string]json.RawMessage{}
	lookup := localTool(tools, "project_lookup__v1")
	f.repo.response["project.lookup"] = json.RawMessage(`{`)
	if _, err := lookup.Execute(t.Context(), discoveryCall(f, "project_lookup__v1", json.RawMessage(`{}`))); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("malformed lookup -> %v", err)
	}
	f.repo.lookup.Items[0].WorkspaceID = "foreign"
	delete(f.repo.response, "project.lookup")
	if _, err := lookup.Execute(t.Context(), discoveryCall(f, "project_lookup__v1", json.RawMessage(`{}`))); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("foreign lookup -> %v", err)
	}
	repositories := localTool(tools, "project_repositories__v1")
	for _, project := range []api.Project{{RootPath: "relative"}, {RootPath: "/root/../foreign"}, {RootPath: "/root", ID: "foreign"}, {RootPath: "/root", ID: "project-a", WorkspaceID: "foreign"}, {RootPath: "/root", ID: "project-a", WorkspaceID: "workspace-a", UserID: "foreign"}} {
		f.repo.response["project.get"], _ = json.Marshal(project)
		if _, err := repositories.Execute(t.Context(), discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a"}`))); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("%#v -> %v", project, err)
		}
	}
	f.repo.response["project.get"] = json.RawMessage(`{`)
	if _, err := repositories.Execute(t.Context(), discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a"}`))); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("malformed project -> %v", err)
	}
}
