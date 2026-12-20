package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 群原生入口只提供已共享能力；私人项目发现须等待明确的群共享准入。
func TestSharedGroupNativeTurnExcludesPrivateProjectDiscovery(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	_, prompt, closeBridge, err := f.worker.LocalCapabilities(ctx, f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeBridge)
	if strings.Contains(prompt, "project_lookup__v1") {
		t.Fatal("群原生轮次暴露私人项目提示")
	}
	session, err := platformmcp.NewSession(ctx, f.run.TurnID, f.run.WorkspaceID, f.bridge.tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	for _, name := range []string{"project_lookup__v1", "project_repositories__v1"} {
		if _, err := session.CallTool(ctx, name, json.RawMessage(`{}`)); err == nil {
			t.Fatalf("群获得私人项目工具 %s", name)
		}
	}
	visible := prompt + workspaceagent.InstructionPrompt(f.lease.Turn.Instructions)
	if strings.Contains(visible, "private identity") || strings.Contains(visible, "private learned method") || strings.Contains(visible, "PRIVATE_INSTRUCTIONS") {
		t.Fatal("群上下文混入私人指令")
	}
}

func newGroupDiscoveryFixture(t *testing.T) (context.Context, *discoveryFixture) {
	t.Helper()
	ctx, group := sharedFixture(t)
	instructions, err := (workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Instructions: sharedInstructionFixture{}})).FreezeInstructionsForTest(ctx, iam.Principal{SubjectID: group.OwnerID}, group.WorkspaceID, "", "", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatal(err)
	}
	f := newDiscoveryFixtureWithRequest(t, workspaceagent.StartTurnRequest{Instructions: instructions, PersonalMemorySnapshotID: workspaceagent.SharedContextSnapshotID, PersonalMemorySnapshotSHA256: workspaceagent.SharedContextDigest()})
	group.ConversationID, group.Binding.ConsumerID = f.run.ConversationID, f.run.ConversationID
	ctx, err = workspaceagent.WithSharedGroupContext(t.Context(), group)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, f
}

// 旧 development/runtime 入口保留原合同；群生产入口已迁到收窄能力的 native 路径。
func TestGroupDiscoveryLegacyEntriesExcludeProjectMemory(t *testing.T) {
	for _, entry := range []string{"development", "runtime"} {
		t.Run(entry, func(t *testing.T) {
			ctx, f := newGroupDiscoveryFixture(t)
			tools, _ := discoveryEntryTools(t, f, ctx, entry)
			if _, err := localTool(tools, "project_lookup__v1").Execute(ctx, discoveryCall(f, "project_lookup__v1", json.RawMessage(`{}`))); err != nil {
				t.Fatal(err)
			}
		})
	}
	ctx, f := newGroupDiscoveryFixture(t)
	tools, _, err := f.worker.LocalProjectToolsForTest(ctx, f.principal, f.run, f.lease.Turn, f.repo.project.ID)
	if err != nil || len(tools) != 2 {
		t.Fatalf("绑定项目的群轮次混入私人记忆工具: tools=%d, %v", len(tools), err)
	}
}

func TestGroupDiscoveryRejectsMismatchedSenderScopeAndServiceIdentity(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	app := f.worker.ConfigPtrForTest().ProjectTools.(*workspaceagent.Application)
	foreign := f.lease.Turn
	foreign.ConversationID = "other-conversation"
	if _, _, err := app.ResolveProjectTools(ctx, f.principal, foreign); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("群绑定与当前轮次不匹配时仍提供工具")
	}
	service := f.principal
	service.Kind = iam.UserKindService
	if _, _, err := app.ResolveProjectTools(ctx, service, f.lease.Turn); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatal("服务身份获得了个人项目查询")
	}
}

func TestGroupDiscoveryRequiresFrozenContextAndBinding(t *testing.T) {
	_, f := newGroupDiscoveryFixture(t)
	for _, mutation := range []string{"context-disabled", "context-empty-id", "context-empty-digest", "binding-disabled", "binding-empty-topic", "no-instructions"} {
		t.Run(mutation, func(t *testing.T) {
			turn := f.lease.Turn
			turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: append([]workspaceagent.InstructionSource(nil), turn.Instructions.Sources...)}
			for i := range turn.Instructions.Sources {
				source := &turn.Instructions.Sources[i]
				switch mutation {
				case "context-disabled":
					if source.Kind == "group_context" {
						source.Enabled = false
					}
				case "context-empty-id":
					if source.Kind == "group_context" {
						source.ID = ""
					}
				case "context-empty-digest":
					if source.Kind == "group_context" {
						source.Digest = ""
					}
				case "binding-disabled":
					if source.Kind == "group_context_binding" {
						source.Enabled = false
					}
				case "binding-empty-topic":
					if source.Kind == "group_context_binding" {
						source.Version = ""
					}
				}
			}
			if mutation == "no-instructions" {
				turn.Instructions = nil
			}
			if workspaceagent.ProjectDiscoveryEnabled(turn) {
				t.Fatal("缺少有效群上下文或群绑定时仍提供目录查询")
			}
		})
	}
}
