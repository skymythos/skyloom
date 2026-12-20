package application

import (
	"context"
	"encoding/json"
	"path"
	"strings"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
)

type groupExecutionFiles interface {
	ReadConversationFile(context.Context, iam.Principal, string, string, workspace.Scope, string, int64, int) (workspace.FileChunk, error)
	ListConversationRepositories(context.Context, iam.Principal, string, string) (workspace.RepositoryList, error)
}
type groupExecutionModes interface {
	GetActionModeSettings(context.Context, iam.Principal, string, string) (chat.ActionModeSettings, error)
	UpdateActionMode(context.Context, iam.Principal, chat.UpdateActionModeRequest) (chat.ActionModeSettings, error)
}

func validateGroupExecutionOptions(q grouphttp.ExecuteRequest) error {
	if q.ActionMode != "" && !chat.ValidActionMode(q.ActionMode) || q.WorkMode != "" && !chat.ValidWorkMode(q.WorkMode) || len(q.Materials) > 64 || len(q.SkillReferences) > 32 {
		return groups.ErrInvalid
	}
	if (q.WorkingRepository != "" || len(q.Materials) > 0) && q.ConversationID == "" {
		return groups.ErrInvalid
	}
	for _, skill := range q.SkillReferences {
		if skill.CapabilityID == "" || skill.ReleaseVersion == "" || skill.Name != "" || skill.Content != "" || skill.Digest != "" {
			return groups.ErrInvalid
		}
	}
	if q.WorkingRepository != "" && !groupExecutionRelativePath(q.WorkingRepository, "repositories/") {
		return groups.ErrInvalid
	}
	seen := map[string]bool{}
	for _, material := range q.Materials {
		if !groupExecutionRelativePath(material, "inputs/") || seen[material] {
			return groups.ErrInvalid
		}
		seen[material] = true
	}
	return nil
}
func groupExecutionRelativePath(value, prefix string) bool {
	return strings.HasPrefix(value, prefix) && len(value) > len(prefix) && path.Clean(value) == value && !strings.ContainsAny(value, "\\\x00\r\n") && !strings.Contains(value, ":")
}

// 只有用户本轮明确选择且已存在于本人会话目录的附件路径进入私人 Turn；共享消息保持原文。
func (x groupChatExecution) groupExecutionText(ctx context.Context, p iam.Principal, q grouphttp.ExecuteRequest, text string) (string, error) {
	if q.WorkingRepository == "" && len(q.Materials) == 0 {
		return text, nil
	}
	files, ok := x.chat.(groupExecutionFiles)
	if !ok {
		return "", groups.ErrWaitingContext
	}
	if q.WorkingRepository != "" {
		repos, err := files.ListConversationRepositories(ctx, p, q.WorkspaceID, q.ConversationID)
		if err != nil {
			return "", err
		}
		found := false
		for _, repo := range repos.Repositories {
			if "repositories/"+repo.Path == q.WorkingRepository {
				found = true
				break
			}
		}
		if !found {
			return "", groups.ErrForbidden
		}
	}
	for _, material := range q.Materials {
		relative := strings.TrimPrefix(material, "inputs/")
		// 原文件读取端口重新核对当前 owner/conversation，且执行实际文件路径与 symlink 约束。
		file, err := files.ReadConversationFile(ctx, p, q.WorkspaceID, q.ConversationID, workspace.ScopeInputs, relative, 0, 1)
		if err != nil {
			return "", err
		}
		if file.File.Path != relative || file.File.Kind != "file" {
			return "", groups.ErrForbidden
		}
	}
	metadata, _ := json.Marshal(struct {
		WorkingRepository string   `json:"workingRepository,omitempty"`
		Materials         []string `json:"materials,omitempty"`
	}{q.WorkingRepository, q.Materials})
	return text + "\n\n本次任务使用的会话文件路径（JSON 数据）：\n" + string(metadata), nil
}
func (x groupChatExecution) applyGroupActionMode(ctx context.Context, p iam.Principal, q grouphttp.ExecuteRequest) error {
	if q.ActionMode == "" {
		return nil
	}
	modes, ok := x.chat.(groupExecutionModes)
	if !ok {
		return groups.ErrWaitingContext
	}
	current, err := modes.GetActionModeSettings(ctx, p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return err
	}
	if current.Conversation == nil {
		return groups.ErrWaitingContext
	}
	if current.Conversation.Mode == q.ActionMode {
		return nil
	}
	_, err = modes.UpdateActionMode(ctx, p, chat.UpdateActionModeRequest{WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, Scope: chat.ActionModeScopeConversation, Mode: q.ActionMode, ExpectedRevision: current.Conversation.Revision})
	return err
}
