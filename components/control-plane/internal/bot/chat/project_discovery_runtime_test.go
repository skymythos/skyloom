package workspaceagent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type discoveryRuntime struct{ lookup, repositories json.RawMessage }

func (r *discoveryRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if !strings.Contains(request.SystemPrompt, "project_lookup__v1") {
		return agentruntime.RuntimeResult{}, fmt.Errorf("缺少项目查询提示")
	}
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	call := agentruntime.RuntimeToolCall{Name: "project_lookup__v1", WorkspaceID: request.WorkspaceID, TurnID: request.TurnID, Arguments: json.RawMessage(`{"query":"common-tools"}`)}
	if r.lookup, err = localTool(tools, call.Name).Execute(ctx, call); err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	call.Name, call.Arguments = "project_repositories__v1", json.RawMessage(`{"projectId":"project-a"}`)
	if r.repositories, err = localTool(tools, call.Name).Execute(ctx, call); err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	return agentruntime.RuntimeResult{Text: "已定位 common-tools 和 easy-filebeat"}, nil
}

func TestUnboundWorkerTurnReceivesExecutableProjectDiscoveryTools(t *testing.T) {
	f := newDiscoveryFixture(t)
	repository := chattest.NewMemoryRepository()
	f.repo.localEventRepository = &localEventRepository{Repository: repository}
	service, err := workspaceagent.New(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "定位 common-tools", IdempotencyKey: "runtime-discovery", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &discoveryRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: f.repo, Runtime: runtime, Principals: workerPrincipalResolver{principal: f.principal}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", Model: "test"}}, ProjectTools: workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service, Workspace: f.workspace}), WorkerID: "discovery", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(iam.WithPrincipal(t.Context(), f.principal)); err != nil || !processed {
		t.Fatalf("ProcessOne=%v, %v", processed, err)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || detail.Turns[0].Status != workspaceagent.TurnSucceeded || detail.Conversation.ProjectID != "" {
		t.Fatalf("运行失败或查询修改绑定: %#v, %v", detail, err)
	}
	if !containsAll(string(runtime.lookup), "common-tools", f.repo.project.RootPath) || !strings.Contains(string(runtime.repositories), "repositories/easy-filebeat") {
		t.Fatalf("lookup=%s, repositories=%s", runtime.lookup, runtime.repositories)
	}
}
