package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectLookupToolPreservesDiscoveryStatusAndRejectsInvalidPages(t *testing.T) {
	f := newDiscoveryFixture(t)
	tool := localTool(discoveryTools(t, f), "project_lookup__v1")
	call := discoveryCall(f, "project_lookup__v1", json.RawMessage(`{}`))
	identity := f.repo.lookup.Items[0]
	next := 1
	for _, result := range []api.ProjectLookupResult{{Status: api.ProjectLookupList, Items: []api.ProjectIdentity{}, Total: 0}, {Status: api.ProjectLookupMatched, Items: []api.ProjectIdentity{identity}, Total: 1}, {Status: api.ProjectLookupAmbiguous, Items: []api.ProjectIdentity{identity}, Total: 2, NextOffset: &next}, {Status: api.ProjectLookupCandidates, Items: []api.ProjectIdentity{identity}, Total: 1}, {Status: api.ProjectLookupNotFound, Items: []api.ProjectIdentity{}, Total: 0}} {
		f.repo.lookup = result
		output, err := tool.Execute(t.Context(), call)
		var got api.ProjectLookupResult
		if err != nil || json.Unmarshal(output, &got) != nil || got.Status != result.Status || got.Total != result.Total {
			t.Fatalf("%#v -> %s, %v", result, output, err)
		}
	}
	for _, raw := range []string{`null`, `{"status":"unknown","items":[],"total":0}`, `{"status":"list","items":[],"total":-1}`, `{"status":"matched","items":[],"total":0}`, `{"status":"ambiguous","items":[],"total":1}`, `{"status":"candidates","items":[],"total":0}`, `{"status":"not_found","items":[],"total":1}`, `{"status":"list","items":[],"total":3,"nextOffset":3}`, `{"status":"list","items":[{"id":"a"}],"total":3,"nextOffset":0}`} {
		f.repo.response = map[string]json.RawMessage{"project.lookup": json.RawMessage(raw)}
		if _, err := tool.Execute(t.Context(), call); err == nil {
			t.Fatalf("接受损坏的分页结果: %s", raw)
		}
	}
}

type failingDiscoveryCloneQueue struct{ *memoryCloneJobs }

func (failingDiscoveryCloneQueue) ListProjectRepositoryClones(context.Context, string, string, string, string) ([]workspaceagent.RepositoryCloneRecord, error) {
	return nil, errors.New("clone queue unavailable")
}

func TestProjectRepositoryDiscoveryIncludesQueuedClonesWithoutExposingRetryInput(t *testing.T) {
	f := newDiscoveryFixture(t)
	app := f.worker.ConfigPtrForTest().ProjectTools.(*workspaceagent.Application)
	queue := &memoryCloneJobs{}
	for _, state := range []string{workspaceagent.RepositoryCloneQueued, workspaceagent.RepositoryCloneRunning, workspaceagent.RepositoryCloneSucceeded, workspaceagent.RepositoryCloneFailed} {
		queue.jobs = append(queue.jobs, workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: state, Path: "repositories/pending", State: state}, UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", MachineID: "", URL: "https://user:PRIVATE_SECRET@example.invalid/repo.git", DestinationKey: "pending"})
	}
	foreign := queue.jobs[0]
	foreign.MachineID, foreign.ID = "machine-b", "foreign-job"
	queue.jobs = append(queue.jobs, foreign)
	(*app.RepositoryCloneJobsPtrForTest()) = queue
	app.ValidateProjectTarget = func(ctx context.Context, _ iam.Principal, _, _ string) error {
		return nil
	}
	f.workspace.list.CloneProgress = []conversationworkspace.RepositoryCloneProgress{{ID: workspaceagent.RepositoryCloneRunning, Path: "pending", Stage: "receiving_objects"}}
	tools, _, err := f.worker.ResolveProjectToolsForTest(executionenvironment.WithMachine(t.Context(), ""), f.principal, f.lease.Turn)
	if err != nil {
		t.Fatal(err)
	}
	tool := localTool(tools, "project_repositories__v1")
	call := discoveryCall(f, "project_repositories__v1", json.RawMessage(`{"projectId":"project-a","query":"pending"}`))
	output, err := tool.Execute(t.Context(), call)
	var result workspaceagent.ProjectRepositoryToolResult
	if err != nil || json.Unmarshal(output, &result) != nil || result.Status != "incomplete" || len(result.CloneProgress) != 2 {
		t.Fatalf("queued clones -> %s, %v", output, err)
	}
	if !strings.Contains(string(output), "receiving_objects") || strings.Contains(string(output), "PRIVATE_SECRET") || strings.Contains(string(output), "foreign-job") {
		t.Fatalf("任务投影泄露信息或丢失实际进度: %s", output)
	}
	(*app.RepositoryCloneJobsPtrForTest()) = failingDiscoveryCloneQueue{queue}
	if _, err := tool.Execute(t.Context(), call); err == nil {
		t.Fatal("克隆队列故障被当作没有仓库")
	}
}
