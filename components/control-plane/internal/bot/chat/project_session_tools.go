package workspaceagent

import (
	"context"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (w *Worker) baseRuntimeTools(ctx context.Context, principal iam.Principal, turn Turn, projects bool) ([]agentruntime.RuntimeTool, string, error) {
	tools, err := frozenSkillTools(turn)
	if err != nil {
		return nil, "", err
	}
	memories, err := w.groupMemoryTools(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	uiTools, err := presentationTools(nil)
	if err != nil {
		return nil, "", err
	}
	tools = append(tools, uiTools...)
	tools = append(tools, memories...)
	if !projects {
		return tools, "", nil
	}
	discovery, prompt, err := w.resolveConversationTools(ctx, principal, turn)
	return append(tools, discovery...), prompt, err
}

func (w *Worker) localProjectTools(ctx context.Context, principal iam.Principal, run native.RunRequest, turn Turn, project string) ([]agentruntime.RuntimeTool, string, error) {
	tools, prompt, err := w.resolveConversationTools(ctx, principal, turn)
	if err != nil || project == "" || turn.PersonalMemorySnapshotID == SharedContextSnapshotID {
		return tools, prompt, err
	}
	repository, ok := w.config.Repository.(projectRepository)
	if !ok {
		return nil, "", ErrCapabilityUnavailable
	}
	memories, err := projectMemoryTools(repository, principal.SubjectID, run.WorkspaceID, project, run.ConversationID, run.TurnID)
	return append(tools, memories...), strings.TrimSpace(prompt + "\n" + projectMemoryPrompt), err
}
