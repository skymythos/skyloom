package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
)

// sessionToolProfile selects which platform tools a native session host gets.
// Design and collaboration tools assume the owner's development machine.
type sessionToolProfile struct {
	prompt                string
	design, collaboration bool
	workflow, projects    bool
}

var (
	developmentToolProfile = sessionToolProfile{prompt: "Platform MCP tools expose authorized platform queries and proposals. Development environment creation forms require user submission. Workflow tools enforce their own planning and execution policy. Never claim platform work succeeded without a trusted result. Work on files and run commands locally in this session's development environment.", design: true, collaboration: true, workflow: true, projects: true}
)

func (w *Worker) sessionTools(ctx context.Context, principal iam.Principal, tracker *designEventTracker, profile sessionToolProfile) ([]agentruntime.RuntimeTool, string, error) {
	lease := tracker.currentLease()
	coordinator, err := w.projectCoordinator(ctx, principal, lease.Turn)
	if err != nil {
		return nil, "", err
	}
	baseTools, projectPrompt, err := w.baseRuntimeTools(ctx, principal, lease.Turn, profile.projects)
	if err != nil {
		return nil, "", err
	}
	request, err := w.sessionPlatformTools(ctx, principal, tracker, baseTools)
	if err != nil {
		return nil, "", err
	}
	prompt := profile.prompt + "\n" + projectPrompt + "\n" + platformAssistantDelegationPrompt
	if coordinator {
		prompt = projectCoordinatorPrompt(projectPrompt) + "\n" + platformAssistantDelegationPrompt
	}
	if w.config.WorkflowTools != nil && profile.workflow && lease.Turn.DesignSession == nil {
		workflowTools, workflowPrompt, resolveErr := w.config.WorkflowTools.ResolveTurnTools(ctx, principal, lease.Turn)
		if resolveErr != nil {
			return nil, "", resolveErr
		}
		request.AdditionalTools = append(request.AdditionalTools, workflowTools...)
		if !coordinator {
			prompt += "\n\n" + workflowPrompt
		}
	}
	if lease.Turn.DesignSession != nil && !profile.design {
		return nil, "", agentruntime.ErrInvalidRuntimeTool
	}
	if lease.Turn.DesignSession != nil {
		if w.config.DesignTools == nil {
			return nil, "", agentruntime.ErrInvalidRuntimeTool
		}
		designRuntime, resolveErr := w.config.DesignTools.ResolveDesignSession(ctx, principal, lease.Turn.WorkspaceID, lease.Turn.ConversationID, lease.Turn.ID, *lease.Turn.DesignSession)
		if resolveErr != nil || strings.TrimSpace(designRuntime.SkillName) == "" || strings.TrimSpace(designRuntime.SkillVersion) == "" || len(designRuntime.Tools) == 0 {
			return nil, "", agentruntime.ErrInvalidRuntimeTool
		}
		designTools, wrapErr := developmentDesignTools(tracker, designRuntime.Tools)
		if wrapErr != nil {
			return nil, "", wrapErr
		}
		request.AdditionalTools = append(request.AdditionalTools, designTools...)
		prompt += "\n\nActive governed System Skill: " + strings.TrimSpace(designRuntime.SkillName) + "@" + strings.TrimSpace(designRuntime.SkillVersion) + ".\n" + strings.TrimSpace(designRuntime.SystemPrompt)
	}
	if w.config.CollaborationTools != nil && profile.collaboration {
		var collaborationPrompt string
		var collaborationTools []agentruntime.RuntimeTool
		collaborationTools, collaborationPrompt, err = w.config.CollaborationTools.ResolveTurnTools(ctx, principal, lease.Turn.WorkspaceID, lease.Turn.ConversationID, lease.Turn.ID)
		if err != nil {
			return nil, "", err
		}
		request.AdditionalTools = append(request.AdditionalTools, collaborationTools...)
		prompt += "\n" + collaborationPrompt
	}
	if lcTools, lcPrompt := w.developmentLocalConnectorTools(ctx, principal, lease.Turn); len(lcTools) > 0 || lcPrompt != "" {
		request.AdditionalTools = append(request.AdditionalTools, lcTools...)
		prompt += lcPrompt
	}
	if w.config.Schedules != nil && lease.Turn.Model.LocalMachineID == "" {
		var askTool agentruntime.RuntimeTool
		for _, candidate := range request.AdditionalTools {
			if candidate.Definition().ProviderName() == NativeAskUserTool {
				askTool = candidate
				break
			}
		}
		schedScope := skybotScheduleToolScope{
			UserID: principal.SubjectID, WorkspaceID: lease.Turn.WorkspaceID,
			ConversationID: lease.Turn.ConversationID, TurnID: lease.Turn.ID,
			FromIMChannel: IsIMChannelTurn(ctx) || hasIMOriginInstruction(lease.Turn.Instructions),
		}
		emitSchedule := func(eventCtx context.Context, event Event) error {
			return tracker.appendEvent(eventCtx, event.Type, event.Data)
		}
		authorizeSched := func(checkCtx context.Context) error {
			current, checkErr := w.config.Principals.ResolveActivePrincipal(checkCtx, principal.SubjectID)
			if checkErr != nil || !current.CanAccessWorkspace(lease.Turn.WorkspaceID) || principalAuthorizationFingerprint(current) != principalAuthorizationFingerprint(principal) {
				return ErrForbidden
			}
			return nil
		}
		if schedTools, schedPrompt, schedErr := w.localSkybotScheduleTools(schedScope, false, askTool, authorizeSched, emitSchedule); schedErr != nil {
			return nil, "", schedErr
		} else if len(schedTools) > 0 {
			request.AdditionalTools = append(request.AdditionalTools, schedTools...)
			prompt += schedPrompt
		}
	}
	tools, err := ResolveTurnRuntimeTools(request)
	if err != nil {
		return nil, "", err
	}
	tools = coordinatorRuntimeTools(tools, coordinator)
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		byName[definition.ProviderName()] = tool
	}
	wrapped, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if ctx.Err() != nil || call.TurnID != lease.Turn.ID || call.WorkspaceID != lease.Turn.WorkspaceID {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		current, err := w.config.Principals.ResolveActivePrincipal(callCtx, principal.SubjectID)
		if err != nil || !current.CanAccessWorkspace(lease.Turn.WorkspaceID) || principalAuthorizationFingerprint(current) != principalAuthorizationFingerprint(principal) {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		active, err := w.config.Repository.LeaseActive(callCtx, tracker.currentLease())
		if err != nil || !active {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		tool, ok := byName[call.Name]
		if !ok {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		return observeRuntimeTool(localconnector.WithTurnLifetime(iam.WithPrincipal(callCtx, current), ctx), tool, call, lease.Turn.Instructions, func(eventCtx context.Context, event Event) error {
			return tracker.appendEvent(eventCtx, event.Type, event.Data)
		})
	}))
	return wrapped, prompt, err
}

func developmentDesignTools(tracker *designEventTracker, tools []agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, error) {
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		byName[definition.ProviderName()] = tool
	}
	return agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		tool, ok := byName[call.Name]
		if !ok {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		output, err := tool.Execute(ctx, call)
		if err != nil {
			return nil, err
		}
		var decoded any
		if json.Unmarshal(output, &decoded) != nil || !tool.ValidateOutput(decoded) {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		if err = tracker.checkpoint(ctx, output); err != nil {
			return nil, err
		}
		return output, nil
	}))
}
