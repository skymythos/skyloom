package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// projectRepository 仅转发具名项目操作；项目与记忆的权威仍在用户开发机。
type projectRepository interface {
	CallProject(context.Context, string, api.Request) (json.RawMessage, error)
}

// CallProject 将已授权主体的项目命令发往其开发机，失败不回退为平台共享项目。
func (r *LocalConversationRepository) CallProject(ctx context.Context, user string, request api.Request) (json.RawMessage, error) {
	if r.usePGAuthority() {
		return callPGProjectOperation(request)
	}
	var result json.RawMessage
	err := r.call(ctx, user, request, &result)
	return result, err
}

// ProjectOperation 校验用户及 Workspace，并只允许显式项目业务操作。
// 例如 project.get + 当前用户的 ProjectID 返回项目；跨 Workspace 查找返回不存在。
func (a *Application) ProjectOperation(ctx context.Context, principal iam.Principal, request api.Request) (json.RawMessage, error) {
	if a == nil || a.turns == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return nil, ErrForbidden
	}
	if request.Operation == "project.purge" {
		return a.purgeProject(ctx, principal, request)
	}
	return a.projectOperation(ctx, principal, request)
}

func (a *Application) projectOperation(ctx context.Context, principal iam.Principal, request api.Request) (json.RawMessage, error) {
	switch request.Operation {
	case api.ThreadDiagnosticOperation, api.ProjectWorkRecallOperation, "project.list", "project.lookup", "project.get", "project.create", "project.update", "project.delete", "project.memory.list", "project.memory.page", "project.memory.upsert", "project.memory.delete",
		"project.main.bind", "project.repository.associate", "project.thread.create", "project.thread.list", "project.thread.get", "project.thread.review", "project.thread.cleanup", "project.thread.operation", "project.thread.admission.close", "project.thread.delivery.get", "project.thread.delivery.capture", "project.thread.archive", "project.thread.snapshot", "project.thread.events", "project.thread.analytics":
	default:
		return nil, ErrInvalid
	}
	repository, ok := a.turns.repository.(projectRepository)
	if !ok {
		return nil, ErrCapabilityUnavailable
	}
	if request.Operation == "project.create" {
		var err error
		request, err = a.prepareProjectRepositories(ctx, principal, request)
		if err != nil {
			return nil, err
		}
	}
	if request.Operation == "project.create" || request.Operation == "project.update" {
		var err error
		request, err = a.prepareProjectLocalDirectories(ctx, principal, request)
		if err != nil {
			return nil, err
		}
	}
	if request.Operation == "project.thread.create" {
		prepared, err := a.prepareThreadCreation(ctx, principal, repository, request)
		if err != nil {
			return nil, err
		}
		request = prepared
	}
	if request.Operation == "project.list" {
		return a.projectListWithColdFallback(ctx, principal, request.WorkspaceID, func() (json.RawMessage, error) {
			return repository.CallProject(ctx, principal.SubjectID, request)
		})
	}
	if request.Operation == "project.thread.list" {
		return a.projectThreadListWithColdFallback(ctx, principal, request.WorkspaceID, request.ProjectID, func() (json.RawMessage, error) {
			return repository.CallProject(ctx, principal.SubjectID, request)
		})
	}
	result, err := repository.CallProject(ctx, principal.SubjectID, request)
	if err == nil {
		err = a.registerProjectWorkbenchMutation(ctx, principal, request, result)
	}
	if err == nil {
		a.syncProjectDirectoryMutation(ctx, principal, request, result)
	}
	if err != nil || request.Operation != "project.create" {
		return result, err
	}
	return a.startCreatedProjectClones(ctx, principal, request, result)
}

func (a *Application) syncProjectDirectoryMutation(ctx context.Context, principal iam.Principal, request api.Request, result json.RawMessage) {
	if a == nil || a.wakeStore == nil {
		return
	}
	switch request.Operation {
	case "project.create", "project.update", "project.main.bind", "project.repository.associate":
		a.upsertProjectDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, result)
	case "project.delete":
		a.removeProjectDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, request.ProjectID, nil)
	case "project.thread.create", "project.thread.resume", "project.thread.archive", "project.thread.cleanup", "project.thread.review":
		a.upsertProjectThreadDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, request.ProjectID, result)
	}
}

func (a *Application) startCreatedProjectClones(ctx context.Context, principal iam.Principal, request api.Request, result json.RawMessage) (json.RawMessage, error) {
	var err error
	var project api.Project
	if json.Unmarshal(result, &project) != nil {
		return nil, ErrInvalid
	}
	if err = a.startBoundRepositoryClones(ctx, principal, request.WorkspaceID, project.ID, "", project.Repositories); err != nil {
		return nil, err
	}
	return result, nil
}

func (a *Application) prepareProjectWorkspace(ctx context.Context, principal iam.Principal, ws, conversation, project string) (conversationworkspace.Binding, error) {
	if project == "" {
		if a.isPGAuthorityActive() {
			return conversationworkspace.Binding{Path: "/workspace", EnvironmentGeneration: 1}, nil
		}
		return a.workspace.Prepare(ctx, principal, ws, conversation)
	}
	// 在目录准备前核验项目状态；Runtime 再按自己的权威 Store 检查，防止竞态。
	raw, err := a.ProjectOperation(ctx, principal, api.Request{Operation: "project.get", WorkspaceID: ws, ProjectID: project})
	if err != nil {
		return conversationworkspace.Binding{}, err
	}
	var value struct {
		Archived bool `json:"archived"`
	}
	if json.Unmarshal(raw, &value) != nil {
		return conversationworkspace.Binding{}, ErrInvalid
	}
	if value.Archived {
		return conversationworkspace.Binding{}, ErrConflict
	}
	preparer, ok := a.workspace.(interface {
		PrepareProject(context.Context, iam.Principal, string, string, string) (conversationworkspace.Binding, error)
	})
	if !ok {
		return conversationworkspace.Binding{}, ErrCapabilityUnavailable
	}
	return preparer.PrepareProject(ctx, principal, ws, conversation, project)
}

func (a *Application) prepareForkedWorkspace(ctx context.Context, principal iam.Principal, ws, conversation, sourceConversation, project string) (conversationworkspace.Binding, error) {
	if project != "" || sourceConversation == "" || sourceConversation == conversation || a.isPGAuthorityActive() {
		return a.prepareProjectWorkspace(ctx, principal, ws, conversation, project)
	}
	if forker, ok := a.workspace.(interface {
		PrepareFork(context.Context, iam.Principal, string, string, string) (conversationworkspace.Binding, error)
	}); ok {
		return forker.PrepareFork(ctx, principal, ws, conversation, sourceConversation)
	}
	binding, err := a.workspace.Prepare(ctx, principal, ws, conversation)
	if err != nil {
		return conversationworkspace.Binding{}, err
	}
	if editor, ok := a.workspace.(conversationFileEditor); ok {
		a.copyForkedFilesViaWorkspace(ctx, principal, ws, sourceConversation, conversation, binding.EnvironmentGeneration, editor)
	}
	return binding, nil
}

func (a *Application) copyForkedFilesViaWorkspace(ctx context.Context, principal iam.Principal, ws, sourceConversation, targetConversation string, generation uint64, editor conversationFileEditor) {
	for _, scope := range []conversationworkspace.Scope{conversationworkspace.ScopeInputs, conversationworkspace.ScopeArtifacts} {
		list, err := a.workspace.ListFiles(ctx, principal, ws, sourceConversation, scope)
		if err != nil {
			continue
		}
		for _, entry := range list.Files {
			if entry.Kind != "file" || entry.Size < 0 || entry.Size > conversationworkspace.MaxFileUploadBytes {
				continue
			}
			raw, readErr := a.readWorkspaceFileComplete(ctx, principal, ws, sourceConversation, scope, entry.Path)
			if readErr != nil || len(raw) > conversationworkspace.MaxFileUploadBytes {
				continue
			}
			_, _ = editor.EditFile(ctx, principal, conversationworkspace.FileEditRequest{
				WorkspaceID:    ws,
				ConversationID: targetConversation,
				Scope:          string(scope),
				Action:         "upload",
				Path:           entry.Path,
				ContentBase64:  base64.StdEncoding.EncodeToString(raw),
				ClientID:       "fork-" + targetConversation,
				RequestID:      "fork-" + targetConversation + "-" + string(scope) + "-" + entry.Path,
				Generation:     generation,
			})
		}
	}
}

func (a *Application) readWorkspaceFileComplete(ctx context.Context, principal iam.Principal, ws, conversation string, scope conversationworkspace.Scope, filePath string) ([]byte, error) {
	var out []byte
	var offset int64
	for {
		chunk, err := a.workspace.ReadFile(ctx, principal, ws, conversation, scope, filePath, offset, conversationworkspace.MaxReadChunk)
		if err != nil {
			return nil, err
		}
		part, err := base64.StdEncoding.DecodeString(chunk.ContentBase64)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		if len(out) > conversationworkspace.MaxFileUploadBytes {
			return nil, conversationworkspace.ErrInvalid
		}
		if chunk.EOF || chunk.NextOffset <= offset {
			return out, nil
		}
		offset = chunk.NextOffset
	}
}

func projectRequestDigest(base, project string) string {
	hash := sha256.Sum256([]byte(base + "\x00project:" + project))
	return hex.EncodeToString(hash[:])
}

func ThreadResourceID(user, workspace, project, key string) string {
	hash := sha256.Sum256([]byte(strings.Join([]string{"thread", user, workspace, project, key}, "\x00")))
	return "thread-" + hex.EncodeToString(hash[:16])
}

func ProjectResourceID(user, workspace, project, key string) string {
	hash := sha256.Sum256([]byte(strings.Join([]string{user, workspace, project, key}, "\x00")))
	return "project-" + hex.EncodeToString(hash[:16])
}
