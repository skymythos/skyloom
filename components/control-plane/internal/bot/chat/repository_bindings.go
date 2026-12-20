package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type RepositoryBindingResolver interface {
	ResolveRepositoryBinding(context.Context, iam.Principal, api.RepositoryBinding) (api.RepositoryBinding, error)
}

func (a *Application) resolveRepositoryBindings(ctx context.Context, principal iam.Principal, input []api.RepositoryBinding) ([]api.RepositoryBinding, error) {
	if len(input) == 0 {
		return nil, nil
	}
	if len(input) > 20 {
		return nil, ErrInvalid
	}
	resolver, ok := a.repositoryCredentials.(RepositoryBindingResolver)
	if !ok || a.repositoryCloneJobs == nil {
		return nil, ErrCapabilityUnavailable
	}
	result := make([]api.RepositoryBinding, 0, len(input))
	seen := map[string]bool{}
	for _, item := range input {
		if strings.TrimSpace(item.ConnectorID) == "" || strings.TrimSpace(item.RepositoryURL) == "" {
			return nil, ErrInvalid
		}
		binding, err := resolver.ResolveRepositoryBinding(ctx, principal, item)
		if err != nil {
			return nil, err
		}
		if seen[binding.RepositoryURL] {
			return nil, ErrInvalid
		}
		seen[binding.RepositoryURL] = true
		binding, err = repositoryBindingDirectory(binding, item.DirectoryName)
		if err != nil {
			return nil, err
		}
		result = append(result, binding)
	}
	return result, nil
}

func repositoryBindingDirectory(binding api.RepositoryBinding, directoryName string) (api.RepositoryBinding, error) {
	if directoryName != "" && !api.ValidRepositoryDirectoryName(directoryName) {
		return binding, ErrInvalid
	}
	name, err := conversationworkspace.RepositoryCloneDirectory(conversationworkspace.RepositoryCloneRequest{URL: binding.RepositoryURL, Directory: directoryName})
	if err != nil {
		return binding, ErrInvalid
	}
	defaultName, defaultErr := conversationworkspace.RepositoryCloneDirectory(conversationworkspace.RepositoryCloneRequest{URL: binding.RepositoryURL})
	binding.DirectoryName = directoryName
	if defaultErr == nil && directoryName == defaultName {
		binding.DirectoryName = ""
	}
	sum := sha256.Sum256([]byte(binding.RepositoryURL))
	binding.Directory = "repo-" + hex.EncodeToString(sum[:8]) + "/" + name
	return binding, nil
}

// 队列失败必须返回调用者；创建记录已经持久化时，使用原幂等键重试补齐队列。
func (a *Application) startBoundRepositoryClones(ctx context.Context, principal iam.Principal, workspace, project, conversation string, bindings []api.RepositoryBinding) error {
	for _, binding := range bindings {
		requestID := "binding:" + binding.Directory
		if strings.Contains(binding.Directory, "/") {
			requestID = "binding:" + strings.SplitN(binding.Directory, "/", 2)[0]
		}
		request := RepositoryCloneStartRequest{RequestID: requestID, RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{WorkspaceID: workspace, ProjectID: project, ConversationID: conversation, URL: binding.RepositoryURL, ConnectorID: binding.ConnectorID, Directory: binding.Directory}}
		var err error
		if project != "" {
			_, err = a.StartProjectRepositoryClone(ctx, principal, request)
		} else {
			_, err = a.startConversationRepositoryClone(ctx, principal, request, 20)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *Application) prepareProjectRepositories(ctx context.Context, principal iam.Principal, request api.Request) (api.Request, error) {
	var project api.Project
	if json.Unmarshal(request.Value, &project) != nil {
		return request, ErrInvalid
	}
	bindings, err := a.resolveRepositoryBindings(ctx, principal, project.Repositories)
	if err != nil {
		return request, err
	}
	project.Repositories = bindings
	request.Value, err = json.Marshal(project)
	return request, err
}

func sameRepositoryBindings(a, b []api.RepositoryBinding) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		left, right := a[i], b[i]
		if left.Directory != right.Directory {
			// 已持久化的旧绑定继续使用旧目录和克隆任务。
			if !strings.HasPrefix(right.Directory, left.Directory+"/") {
				return false
			}
			left.Directory = right.Directory
		}
		if left != right {
			return false
		}
	}
	return true
}
