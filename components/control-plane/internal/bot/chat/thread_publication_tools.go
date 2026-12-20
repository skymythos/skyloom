package workspaceagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ThreadPublication 只由当前 Thread 的只读仓库登记和受限工具输入组装。
type ThreadPublication struct {
	ConnectorID, RepositoryURL, Branch, BaseBranch, Head, Title, Body string
}

// ThreadPublicationResult 是 Provider 确认的远端事实，不表示已合并。
type ThreadPublicationResult struct {
	ThreadID   string `json:"threadId"`
	Title      string `json:"title"`
	Provider   string `json:"provider"`
	Number     int    `json:"number"`
	URL        string `json:"url"`
	Branch     string `json:"branch"`
	BaseBranch string `json:"baseBranch"`
	Head       string `json:"head"`
	Summary    string `json:"summary"`
}

// ThreadMergeRequestPublisher 使用当前用户凭据创建或复用 PR/MR，不接收 Task 生命周期。
type ThreadMergeRequestPublisher interface {
	PublishThreadMergeRequest(context.Context, string, ThreadPublication) (ThreadPublicationResult, error)
}

type threadPublicationEvents interface {
	AppendLocalEvent(context.Context, string, string, string, string, Event) error
}

func (w *Worker) localThreadPublicationTools(principal iam.Principal, run native.RunRequest, accepted api.Accept) ([]agentruntime.RuntimeTool, error) {
	conversation := accepted.Conversation
	if conversation.ThreadID == "" || conversation.ThreadID != run.ConversationID || conversation.ProjectID == "" {
		return nil, nil
	}
	repository, ok := w.config.Repository.(projectRepository)
	events, recordsEvents := w.config.Repository.(threadPublicationEvents)
	if !ok || !recordsEvents {
		return nil, ErrCapabilityUnavailable
	}
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "project_thread_publish", Version: "v1",
		Description:  "在原生 Git helper 已推送当前 Thread 的登记分支后，为精确提交创建或复用 PR/MR。目标取项目主分支，返回真实 URL；不推送、不合并，不接受仓库 URL 或目标分支覆盖。失败时报告阻塞。",
		InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false,"required":["repositoryPath","head","title","body"],"properties":{"repositoryPath":{"type":"string","minLength":1,"maxLength":4096},"head":{"type":"string","pattern":"^([a-f0-9]{40}|[a-f0-9]{64})$"},"title":{"type":"string","minLength":1,"maxLength":500},"body":{"type":"string","maxLength":65536}}}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["threadId","title","provider","number","url","branch","baseBranch","head","summary"]}`), Timeout: 60 * time.Second, MaxOutputBytes: 128 << 10}
	executor := threadPublicationTool{principal: principal, run: run, conversation: conversation, repository: repository, events: events, publisher: w.config.ThreadPublisher}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(executor.execute))
}

type threadPublicationTool struct {
	principal    iam.Principal
	run          native.RunRequest
	conversation api.Conversation
	repository   projectRepository
	events       threadPublicationEvents
	publisher    ThreadMergeRequestPublisher
}

func (tool threadPublicationTool) execute(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if !tool.authorized(ctx, call) {
		return nil, ErrForbidden
	}
	var input struct{ RepositoryPath, Head, Title, Body string }
	if json.Unmarshal(call.Arguments, &input) != nil {
		return nil, ErrInvalid
	}
	publication, err := readThreadPublication(ctx, tool.repository, tool.principal.SubjectID, tool.conversation, input.RepositoryPath)
	if err != nil {
		return nil, err
	}
	publication.Head, publication.Title, publication.Body = input.Head, strings.TrimSpace(input.Title), input.Body
	if tool.publisher == nil {
		return nil, ErrCapabilityUnavailable
	}
	result, err := tool.publisher.PublishThreadMergeRequest(ctx, tool.principal.SubjectID, publication)
	if err != nil {
		return nil, err
	}
	result.ThreadID, result.Title = tool.run.ConversationID, publication.Title
	result.Summary = fmt.Sprintf("PR/MR 已创建或复用：%s（%s #%d，%s → %s，commit %s；尚未合并）", result.URL, result.Provider, result.Number, result.Branch, result.BaseBranch, result.Head)
	output, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if err = tool.events.AppendLocalEvent(ctx, tool.principal.SubjectID, tool.run.WorkspaceID, tool.run.ConversationID, tool.run.TurnID, Event{Type: "thread.publication", Data: output}); err != nil {
		return nil, err // 远端可能已成功；下次调用先查找既有 PR/MR，不能重复发布。
	}
	return output, nil
}

func (tool threadPublicationTool) authorized(ctx context.Context, call agentruntime.RuntimeToolCall) bool {
	current, ok := iam.PrincipalFromContext(ctx)
	return ok && current.SubjectID == tool.principal.SubjectID && current.CanAccessWorkspace(tool.run.WorkspaceID) &&
		call.WorkspaceID == tool.run.WorkspaceID && call.TurnID == tool.run.TurnID && call.Name == "project_thread_publish__v1"
}

func readThreadPublication(ctx context.Context, repository projectRepository, user string, conversation api.Conversation, path string) (ThreadPublication, error) {
	raw, err := repository.CallProject(ctx, user, api.Request{Operation: "project.thread.get", WorkspaceID: conversation.WorkspaceID, ProjectID: conversation.ProjectID, ConversationID: conversation.ThreadID})
	if err != nil {
		return ThreadPublication{}, err
	}
	var thread api.Thread
	if json.Unmarshal(raw, &thread) != nil || !sameThreadPublicationScope(thread, conversation, user) {
		return ThreadPublication{}, ErrForbidden
	}
	if thread.State != api.ThreadActive || thread.Archived || thread.Kind == "discussion" {
		return ThreadPublication{}, ErrConflict
	}
	base, err := api.ProjectBaseBranch(thread.Context.Project.Instructions)
	if err != nil {
		return ThreadPublication{}, ErrInvalid
	}
	for _, registered := range thread.Repositories {
		if registered.Path != path {
			continue
		}
		publication, err := registeredThreadPublication(registered, thread.Name, base)
		publication.ConnectorID = threadPublicationConnector(thread, registered)
		return publication, err
	}
	return ThreadPublication{}, ErrForbidden
}

func threadPublicationConnector(thread api.Thread, registered api.ThreadRepository) string {
	for _, binding := range thread.Context.Project.Repositories {
		if binding.Directory == registered.Path && binding.RepositoryURL == registered.RemoteURL {
			return binding.ConnectorID
		}
	}
	return ""
}

func sameThreadPublicationScope(thread api.Thread, conversation api.Conversation, user string) bool {
	return thread.ID == conversation.ThreadID && thread.ProjectID == conversation.ProjectID && thread.WorkspaceID == conversation.WorkspaceID &&
		thread.Context.Project.UserID == user && thread.Context.Project.ID == conversation.ProjectID && thread.Context.Project.WorkspaceID == conversation.WorkspaceID
}

func registeredThreadPublication(registered api.ThreadRepository, name, base string) (ThreadPublication, error) {
	if registered.RemoteURL == "" || registered.Branch != "skybot/"+name || registered.BaseBranch == "" || registered.WorktreePath == "" || registered.Branch == registered.BaseBranch {
		return ThreadPublication{}, ErrCapabilityUnavailable
	}
	if base == "" {
		if registered.BaseBranch != "main" && registered.BaseBranch != "master" {
			return ThreadPublication{}, ErrConflict
		}
	} else if registered.BaseBranch != base {
		return ThreadPublication{}, ErrConflict
	}
	return ThreadPublication{RepositoryURL: registered.RemoteURL, Branch: registered.Branch, BaseBranch: registered.BaseBranch}, nil
}
