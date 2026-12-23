package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
)

func TestProjectDiscoveryPreservesEnvironmentAcrossNativeAndDevelopmentTools(t *testing.T) {
	for _, entry := range []string{"native", "development", "runtime", "local-model"} {
		t.Run(entry, func(t *testing.T) {
			f := newDiscoveryFixture(t)
			machine := "machine-a"
			ctx := executionenvironment.WithMachine(t.Context(), machine)
			constraint := executionenvironment.RuntimeConstraint{OwnerID: "user-a", MachineID: machine, Generation: 7}
			ctx = executionenvironment.WithRuntimeConstraint(ctx, constraint)
			if entry == "local-model" {
				ctx = t.Context()
				f.lease.Turn.Model.LocalMachineID = machine
			}
			tools, prompt := discoveryEntryTools(t, f, ctx, entry)
			if !strings.Contains(prompt, "project_lookup__v1") {
				t.Fatal("缺少查询工具提示")
			}
			callCtx := executionenvironment.WithMachine(t.Context(), "foreign-machine")
			for _, name := range []string{"project_lookup__v1", "project_repositories__v1"} {
				raw := json.RawMessage(`{}`)
				if name == "project_repositories__v1" {
					raw = json.RawMessage(`{"projectId":"project-a"}`)
				}
				if _, err := localTool(tools, name).Execute(callCtx, discoveryCall(f, name, raw)); err != nil {
					t.Fatal(err)
				}
			}
			for _, observed := range append(f.repo.contexts, f.workspace.ctx) {
				if selected, explicit := executionenvironment.Selected(observed); !explicit || selected != machine {
					t.Fatalf("查询更换了机器: %q, %v", selected, explicit)
				}
				if entry != "local-model" {
					if got, ok := executionenvironment.RuntimeConstraintFromContext(observed); !ok || got != constraint {
						t.Fatal("丢失冻结环境约束")
					}
				}
			}
		})
	}
}

func discoveryEntryTools(t *testing.T, f *discoveryFixture, ctx context.Context, entry string) ([]agentruntime.RuntimeTool, string) {
	t.Helper()
	if entry == "native" {
		_, prompt, closeBridge, err := f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(closeBridge)
		return f.bridge.tools, prompt
	}
	if entry == "development" {
		tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: f.repo, Lease: f.lease})
		tools, prompt, err := f.worker.SessionToolsForTest(ctx, f.principal, tracker, workspaceagent.DevelopmentToolProfile)
		if err != nil {
			t.Fatal(err)
		}
		return tools, prompt
	}
	tools, prompt, err := f.worker.BaseRuntimeToolsForTest(ctx, f.principal, f.lease.Turn, true)
	if err != nil {
		t.Fatal(err)
	}
	return tools, prompt
}

func TestProjectDiscoveryPinsPlatformEnvironmentAndFencesFinishedTurn(t *testing.T) {
	f := newDiscoveryFixture(t)
	tools := discoveryTools(t, f)
	tool := localTool(tools, "project_lookup__v1")
	call := discoveryCall(f, "project_lookup__v1", json.RawMessage(`{}`))
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tool.Execute(canceled, call); !errors.Is(err, context.Canceled) || len(f.repo.requests) != 0 {
		t.Fatal("已取消的工具请求仍查询")
	}
	if _, err := tool.Execute(executionenvironment.WithMachine(t.Context(), "foreign"), call); err != nil {
		t.Fatal(err)
	}
	if selected, explicit := executionenvironment.Selected(f.repo.contexts[0]); !explicit || selected != "" {
		t.Fatal("平台环境未固定")
	}
	service, err := workspaceagent.New(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CancelTurn(t.Context(), "user-a", f.run.WorkspaceID, f.run.ConversationID, f.run.TurnID, f.lease.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	before := len(f.repo.requests)
	if _, err := tool.Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || len(f.repo.requests) != before {
		t.Fatalf("Turn 结束后仍查询: %v", err)
	}
}

func TestProjectDiscoveryStopsWithLifetimeAndDoesNotExposePersonalToolsToCowork(t *testing.T) {
	f := newDiscoveryFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	tools, _, err := f.worker.ResolveProjectToolsForTest(ctx, f.principal, f.lease.Turn)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := localTool(tools, "project_lookup__v1").Execute(t.Context(), discoveryCall(f, "project_lookup__v1", json.RawMessage(`{}`))); err == nil || len(f.repo.requests) != 0 {
		t.Fatal("会话生命周期结束后仍查询")
	}
	tracker := workspaceagent.NewDesignEventTrackerForTest(workspaceagent.TestDesignEventTracker{Repository: f.repo, Lease: f.lease})
	tools, prompt, err := f.worker.SessionToolsForTest(t.Context(), f.principal, tracker, workspaceagent.SessionToolProfileForTest(workspaceagent.TestSessionToolProfile{Prompt: "Platform MCP tools."}))
	if err != nil || len(businessTools(t, tools)) != 0 || strings.Contains(prompt, "project_lookup") {
		t.Fatalf("Cowork 获得个人项目工具: %s, %v", prompt, err)
	}
	app := f.worker.ConfigPtrForTest().ProjectTools.(*workspaceagent.Application)
	shared := f.lease.Turn
	shared.PersonalMemorySnapshotID = workspaceagent.SharedContextSnapshotID
	if tools, prompt, err := app.ResolveProjectTools(t.Context(), f.principal, shared); err != nil || len(tools) != 0 || prompt != "" {
		t.Fatal("共享上下文获得个人项目工具")
	}
	foreign := f.lease.Turn
	foreign.UserID = "foreign"
	if _, _, err := app.ResolveProjectTools(t.Context(), f.principal, foreign); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("接受跨用户工具绑定")
	}
}
