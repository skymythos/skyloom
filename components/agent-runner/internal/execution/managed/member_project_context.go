package managed

import (
	"context"
	"errors"
	"strconv"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

// memberProjectID 返回本次执行的项目范围。带冻结 MemoryContext 的新请求必须证明会话真实存在、
// 且其当前项目绑定与 CP 冻结的项目完全一致（含“确无项目”）；缺失、读取失败或变化都失败关闭，
// 不读取另一个项目，也不降级为无项目全局范围。升级前遗留的无 MemoryContext 请求保持旧行为。
var errMemberFrozenProjectMismatch = errors.New("member frozen memory project no longer matches conversation binding")

func (e *MemberExecutionEngine) memberProjectID(ctx context.Context, request managedrole.StartRequest) (string, error) {
	frozen := request.MemoryContext
	if e.conversations == nil || request.ConversationID == "" {
		if frozen != nil {
			return "", errMemberFrozenProjectMismatch
		}
		return "", nil
	}
	binding, err := e.conversations.Binding(ctx, request.WorkspaceID, request.ConversationID)
	if frozen == nil {
		if errors.Is(err, conversations.ErrNotFound) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return binding.ProjectID, nil
	}
	if err != nil {
		return "", err
	}
	if frozen.WorkspaceID != request.WorkspaceID || binding.ProjectID != frozen.ProjectID {
		return "", errMemberFrozenProjectMismatch
	}
	return binding.ProjectID, nil
}

func (e *MemberExecutionEngine) memberProjectContext(ctx context.Context, request managedrole.StartRequest) (string, error) {
	projectID, err := e.memberProjectID(ctx, request)
	if err != nil || projectID == "" {
		return "", err
	}
	detail, err := e.conversations.StateDetail(ctx, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return "", err
	}
	if detail.Conversation.ProjectID != projectID {
		return "", errors.New("member project binding changed")
	}
	snapshot, foundTurn := acceptedMemberInstructions(detail.Turns, request.TurnID)
	if !foundTurn && request.InstructionContext != "" {
		return "", errors.New("member frozen instruction Turn is missing")
	}
	project, err := e.conversations.ProjectContext(ctx, request.WorkspaceID, projectID)
	if err != nil {
		return "", err
	}
	// 准入快照同时固定指令和项目记忆检索结果，重试不读取当前记忆。
	if snapshot != nil {
		project.Project.Instructions = ""
	}
	project.Memories, err = acceptedProjectMemories(snapshot)
	if err != nil {
		return "", err
	}
	return "\n\n" + conversations.ProjectRuntimeContext(project), nil
}

func acceptedProjectMemories(snapshot *api.InstructionSnapshot) ([]api.ProjectMemory, error) {
	var memories []api.ProjectMemory
	if snapshot == nil {
		return memories, nil
	}
	for _, source := range snapshot.Sources {
		if !source.Enabled || source.Kind != "project_memory" {
			continue
		}
		revision, err := strconv.ParseUint(source.Version, 10, 64)
		if err != nil {
			return nil, conversations.ErrInvalid
		}
		memories = append(memories, api.ProjectMemory{ID: source.ID, Title: source.Name, Content: source.Content, Revision: revision})
	}
	return memories, nil
}

func acceptedMemberInstructions(turns []api.Turn, id string) (*api.InstructionSnapshot, bool) {
	for _, turn := range turns {
		if turn.ID == id {
			return turn.Instructions, true
		}
	}
	return nil, false
}
