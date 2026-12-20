package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type memberInstructionConversationReader struct {
	detail workspaceagent.ConversationDetail
	err    error
	calls  int
}

func (r *memberInstructionConversationReader) GetConversation(_ context.Context, user, workspaceID, conversationID string) (workspaceagent.ConversationDetail, error) {
	r.calls++
	if user != "user-a" || workspaceID != "workspace-a" || conversationID != "conversation-a" {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrForbidden
	}
	return r.detail, r.err
}

func TestManagedRoleInheritsOnlyFrozenPersonalAndProjectRules(t *testing.T) {
	t.Parallel()
	reader := &memberInstructionConversationReader{detail: workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"},
		Turns: []workspaceagent.Turn{{ID: "parent-turn", ConversationID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a", Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{
			{Kind: "personal", Name: "个人", Version: "4", Content: "只给有证据的结论", Enabled: true},
			{Kind: "project", Name: "项目", Version: "7", Content: "检查回归测试", Enabled: true},
			{Kind: "system_skill", Name: "平台 Skill", Version: "2", Content: "必须读取 system_skill_read__v1", Enabled: true},
			{Kind: "personal", Name: "停用", Content: "停用内容", Enabled: false},
		}}}},
	}}
	preparer := managedRoleRuntimePreparer{instructions: reader}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	input := managedruntime.StartRequest{UserID: "user-a", TurnID: "parent-turn", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a"}, Instruction: "请审查改动"}
	got, err := preparer.memberInstructionContext(t.Context(), principal, input)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"只给有证据的结论", "检查回归测试"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	for _, forbidden := range []string{"system_skill_read", "平台 Skill", "停用内容", "请审查改动"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("unavailable or disabled rule %q leaked into %q", forbidden, got)
		}
	}
}

func TestManagedRoleDirectDispatchHasNoFrozenRulesToInherit(t *testing.T) {
	t.Parallel()
	reader := &memberInstructionConversationReader{detail: workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"},
		Turns:        []workspaceagent.Turn{{ID: "direct-turn", ConversationID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"}},
	}}
	preparer := managedRoleRuntimePreparer{instructions: reader}
	input := managedruntime.StartRequest{UserID: "user-a", TurnID: "direct-turn", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a"}, Instruction: "直接委派"}
	got, err := preparer.memberInstructionContext(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, input)
	if err != nil || got != "" || reader.calls != 1 {
		t.Fatalf("direct member instruction = %q, %v, calls=%d", got, err, reader.calls)
	}
}

func TestManagedRoleInstructionInheritanceFailsClosedOnMismatchedTurn(t *testing.T) {
	t.Parallel()
	reader := &memberInstructionConversationReader{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"}, Turns: []workspaceagent.Turn{{ID: "different-turn", ConversationID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"}}}}
	preparer := managedRoleRuntimePreparer{instructions: reader}
	input := managedruntime.StartRequest{UserID: "user-a", TurnID: "requested-turn", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a"}, Instruction: "delegate"}
	if _, err := preparer.memberInstructionContext(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, input); !errors.Is(err, managedruntime.ErrUnavailable) {
		t.Fatalf("wrong turn should fail closed: %v", err)
	}
}

func TestManagedRoleLargeFrozenChineseInstructionsRemainSeparateFromTask(t *testing.T) {
	t.Parallel()
	personal := strings.Repeat("文", 6000)
	project := strings.Repeat("项", 8000)
	reader := &memberInstructionConversationReader{detail: workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a"},
		Turns: []workspaceagent.Turn{{ID: "parent-turn", ConversationID: "conversation-a", WorkspaceID: "workspace-a", UserID: "user-a", Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{
			{Kind: "personal", Name: "个人", Version: "5", Content: personal, Enabled: true},
			{Kind: "project", Name: "项目", Version: "8", Content: project, Enabled: true},
		}}}},
	}}
	preparer := managedRoleRuntimePreparer{instructions: reader, models: &managedRoleModelFixture{}, capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
		return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}}, nil
	}}
	input := managedruntime.StartRequest{UserID: "user-a", InvocationID: "invocation-a", SessionID: "session-a", TurnID: "parent-turn", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace-a", ConversationID: "conversation-a"}, Definition: managedruntime.Definition{AgentID: "agent-a", ReleaseID: "release-a", ReleaseDigest: "sha256:release", RolePrompt: "已发布审查角色"}, Instruction: "审查变更"}
	wire, err := preparer.Prepare(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, input)
	if err != nil {
		t.Fatal(err)
	}
	if wire.Instruction != input.Instruction || wire.RolePrompt != input.Definition.RolePrompt || !strings.Contains(wire.InstructionContext, personal) || !strings.Contains(wire.InstructionContext, project) || len(wire.InstructionContext) <= 16<<10 {
		t.Fatalf("large rules not independently preserved: task=%q role=%q contextBytes=%d", wire.Instruction, wire.RolePrompt, len(wire.InstructionContext))
	}
	if err := wire.Validate(); err != nil {
		t.Fatalf("valid 6000-character Chinese rule rejected: %v", err)
	}
}
