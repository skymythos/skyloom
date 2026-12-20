package agentsession

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (m *Manager) validateRunInput(owner string, generation uint64, input agentbotv1.RunRequest, publish func(agentbotv1.Event) error) (agentbotv1.RunRequest, time.Time, error) {
	if owner != m.cfg.OwnerID || generation != m.cfg.Generation {
		return input, time.Time{}, &requestError{requestForbidden, "forbidden"}
	}
	if publish == nil {
		return input, time.Time{}, &requestError{requestInvalid, "event consumer required"}
	}
	if !validRunIdentity(input, generation) || strings.TrimSpace(input.Prompt) == "" || validateGitCredentials(input.GitCredentials) != nil || agentbotv1.ValidateLarkCLIConnections(input.LarkCLI) != nil {
		return input, time.Time{}, &requestError{requestInvalid, "invalid request"}
	}
	var err error
	input, err = m.validateRunModel(input)
	if err != nil {
		return input, time.Time{}, err
	}
	input, err = m.validateRunConfiguration(input)
	if err != nil {
		return input, time.Time{}, err
	}
	boundary, err := parseRunBoundary(input.ContextBoundary)
	if err != nil {
		return input, time.Time{}, err
	}
	return input, boundary, nil
}

func parseRunBoundary(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	boundary, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, &requestError{requestInvalid, "invalid context boundary"}
	}
	return boundary, nil
}

func runTurnDeadline(ctx context.Context, seconds int) (context.Context, context.CancelFunc) {
	if seconds <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
}

func (m *Manager) validateRunModel(input agentbotv1.RunRequest) (agentbotv1.RunRequest, error) {
	if input.SmartApprovalModel != nil {
		copied := *input.SmartApprovalModel
		if validateModel(copied) != nil {
			input.SmartApprovalModel = nil
		} else {
			input.SmartApprovalModel = &copied
		}
	}
	if input.Model.SubscriptionRevision != "" {
		if err := m.validateSubscriptionInput(input); err != nil {
			return input, err
		}
		return input, nil
	}
	if input.LocalCLI == nil {
		if validateModel(input.Model) != nil {
			return input, &requestError{requestInvalid, "invalid model"}
		}
		return input, nil
	}
	if !m.validLocalCLIInput(input) {
		return input, &requestError{requestInvalid, "invalid local CLI request"}
	}
	local := *input.LocalCLI
	input.LocalCLI = &local
	identity, _ := json.Marshal(local)
	input.Model = agentbotv1.Model{Protocol: "local_cli", ModelID: local.ModelID, Identity: string(identity)}
	return input, nil
}

func (m *Manager) validLocalCLIInput(input agentbotv1.RunRequest) bool {
	return m.cfg.LocalCLIEnvironment != nil && input.MemberID != "" && input.LocalCLI.Validate() == nil &&
		input.LocalCLI.RuntimeID == input.RuntimeID && input.Model.IsZero() && len(input.GitCredentials) == 0 && len(input.LarkCLI) == 0
}

func (m *Manager) validateRunConfiguration(input agentbotv1.RunRequest) (agentbotv1.RunRequest, error) {
	_, installed := m.cfg.Commands[input.RuntimeID]
	modelProtocol := string(input.Model.Protocol)
	supported := agentruntime.Supports(input.RuntimeID, modelProtocol)
	if input.Model.SubscriptionRevision != "" {
		supported = agentruntime.SupportsChatRuntime(input.RuntimeID, modelProtocol)
	}
	if !installed || (input.LocalCLI == nil && !supported) {
		return input, &requestError{requestConflict, "runtime not installed"}
	}
	if input.ActionMode != "automatic" && input.ActionMode != "confirm_each" && input.ActionMode != "smart_approval" {
		return input, &requestError{requestInvalid, "invalid action mode"}
	}
	return validRunModesAndResume(input)
}

func validRunModesAndResume(input agentbotv1.RunRequest) (agentbotv1.RunRequest, error) {
	if input.WorkMode == "" {
		input.WorkMode = "default"
	}
	if input.WorkMode != "default" && input.WorkMode != "plan" {
		return input, &requestError{requestInvalid, "invalid work mode"}
	}
	if input.ThreadPassResume != nil && !validThreadPassResume(input) {
		return input, &requestError{requestInvalid, "invalid thread pass resume"}
	}
	if input.MemberResume != nil && !validMemberResume(input) {
		return input, &requestError{requestInvalid, "invalid member resume"}
	}
	return input, nil
}

func validMemberResume(input agentbotv1.RunRequest) bool {
	return input.MemberResume != nil && input.MemberID != "" &&
		!input.ProjectCoordinator && !input.ThreadExecution && input.ThreadPassResume == nil &&
		strings.TrimSpace(input.MemberResume.NativeSessionID) != ""
}

func validThreadPassResume(input agentbotv1.RunRequest) bool {
	resume := input.ThreadPassResume
	return resume != nil && threadPassesEnabled(input) &&
		resume.StartPass >= 2 && resume.StartPass <= maxThreadPasses &&
		resume.MaxPasses == maxThreadPasses &&
		strings.TrimSpace(resume.NativeSessionID) != ""
}

func (m *Manager) validateSubscriptionInput(input agentbotv1.RunRequest) error {
	if input.Model.ValidateSubscription(input.RuntimeID) != nil ||
		input.LocalCLI != nil || input.MemberID != "" || input.ProjectCoordinator || input.ThreadExecution {
		return &requestError{requestConflict, "subscription unavailable in this session"}
	}
	switch input.Model.ProviderID {
	case agentbotv1.QwenSubscriptionProvider:
		if m.cfg.SubscriptionEnvironment == nil || (input.WorkMode != "" && input.WorkMode != "default") {
			return &requestError{requestConflict, "subscription unavailable in this session"}
		}
	case agentbotv1.OpenAISubscriptionProvider:
		if m.cfg.SubscriptionModelRoute == nil {
			return &requestError{requestConflict, "subscription unavailable in this session"}
		}
	default:
		return &requestError{requestConflict, "subscription unavailable in this session"}
	}
	return nil
}

func validRunIdentity(input agentbotv1.RunRequest, generation uint64) bool {
	if input.RuntimeGeneration != generation || (input.MemberID != "" && !validID(input.MemberID)) {
		return false
	}
	for _, value := range []string{input.WorkspaceID, input.ConversationID, input.TurnID, input.RuntimeID} {
		if !validID(value) {
			return false
		}
	}
	return true
}

func (m *Manager) reserveRunWorkspace(ctx context.Context, input agentbotv1.RunRequest) (context.Context, string, func(), error) {
	ctx, releaseRun, err := m.beginConversationRun(ctx, input.WorkspaceID, input.ConversationID)
	if err != nil {
		return ctx, "", nil, err
	}
	if err = m.authorizeConversation(ctx, input.WorkspaceID, input.ConversationID); err != nil {
		releaseRun()
		return ctx, "", nil, err
	}
	runContext, directory, releaseProject, err := m.resolveRunWorkspace(ctx, input)
	if err != nil {
		releaseRun()
		return runContext, "", nil, err
	}
	return runContext, directory, func() {
		if releaseProject != nil {
			releaseProject()
		}
		releaseRun()
	}, nil
}

func (m *Manager) resolveRunWorkspace(ctx context.Context, input agentbotv1.RunRequest) (context.Context, string, func(), error) {
	workingDirectory, err := m.workingDirectory(ctx, input.WorkspaceID, input.ConversationID)
	if err != nil {
		return ctx, "", nil, &requestError{requestConflict, "workspace unavailable"}
	}
	ctx, err = m.threadExecutionContext(ctx, input.WorkspaceID, input.ConversationID, workingDirectory)
	if err != nil {
		return ctx, "", nil, &requestError{requestConflict, "thread workspace unavailable"}
	}
	var releaseProject func()
	if input.MemberID != "" {
		// 人工输入等待仍属于原 Run，真实停止后才交接项目目录。
		releaseProject, err = acquireRoleProject(ctx, workingDirectory)
		if err != nil {
			return ctx, "", nil, err
		}
	}
	if input.LocalCLI != nil {
		// 排队后复验 profile，不能使用等待期间被替换的二进制或配置。
		if _, err = m.cfg.LocalCLIEnvironment(ctx, input); err != nil {
			if releaseProject != nil {
				releaseProject()
			}
			return ctx, "", nil, &requestError{requestConflict, "local CLI profile unavailable"}
		}
	}
	return ctx, workingDirectory, releaseProject, nil
}
