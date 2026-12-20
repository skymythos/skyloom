package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// LocalConnectorBridge 提供用户本机 local-connector 的状态查询、受控工具转发与持久命令作业能力。
type LocalConnectorBridge interface {
	Status(ctx context.Context, userID string) (localconnector.Status, error)
	RelayToolRPC(ctx context.Context, userID, method string, params json.RawMessage) (json.RawMessage, error)
	ExecuteJob(ctx context.Context, req localconnector.ExecuteJobRequest) (localconnector.JobResult, error)
}

// SetLocalConnector 注入本机伴侣连接器桥接端口，应在服务对外接收请求前调用。
func (a *Application) SetLocalConnector(bridge LocalConnectorBridge) error {
	if a == nil {
		return ErrInvalid
	}
	a.localConnector = bridge
	return nil
}

func normalizeLocalDirectoryKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	norm := strings.ReplaceAll(trimmed, "\\", "/")
	return strings.ToLower(strings.TrimRight(norm, "/"))
}

func (a *Application) resolveLocalDirectoryBindings(ctx context.Context, principal iam.Principal, input []api.LocalDirectoryBinding) ([]api.LocalDirectoryBinding, error) {
	if len(input) == 0 {
		return nil, nil
	}
	if len(input) > 20 {
		return nil, ErrInvalid
	}
	var status *localconnector.Status
	if a.localConnector != nil {
		loaded, err := a.localConnector.Status(ctx, principal.SubjectID)
		if err != nil {
			return nil, ErrCapabilityUnavailable
		}
		if loaded.EnvironmentTier == localconnector.TierWorkstation {
			return nil, ErrConflict
		}
		status = &loaded
	}
	return normalizeAuthorizedLocalDirectories(input, status)
}

func normalizeAuthorizedLocalDirectories(input []api.LocalDirectoryBinding, status *localconnector.Status) ([]api.LocalDirectoryBinding, error) {
	seen := make(map[string]struct{}, len(input))
	result := make([]api.LocalDirectoryBinding, 0, len(input))
	for _, item := range input {
		if !api.ValidLocalDirectoryBinding(item) {
			return nil, ErrInvalid
		}
		if _, err := localconnector.ValidateDirectoryPath(item.Path); err != nil {
			return nil, ErrInvalid
		}
		key := normalizeLocalDirectoryKey(item.Path)
		if _, dup := seen[key]; dup {
			return nil, ErrInvalid
		}
		seen[key] = struct{}{}
		resolved, err := matchAuthorizedDirectory(item, key, status)
		if err != nil {
			return nil, err
		}
		result = append(result, resolved)
	}
	return result, nil
}

func matchAuthorizedDirectory(item api.LocalDirectoryBinding, key string, status *localconnector.Status) (api.LocalDirectoryBinding, error) {
	if status == nil {
		return item, nil
	}
	for _, dir := range status.DispatchedDirectories {
		if normalizeLocalDirectoryKey(dir.Path) != key {
			continue
		}
		return api.LocalDirectoryBinding{
			ID:     dir.ID,
			Path:   dir.Path,
			Label:  dir.Label,
			Branch: dir.Branch,
		}, nil
	}
	return api.LocalDirectoryBinding{}, ErrForbidden
}

func sameLocalDirectoryBindings(a, b []api.LocalDirectoryBinding) bool {
	return slices.Equal(a, b)
}

func (a *Application) prepareProjectLocalDirectories(ctx context.Context, principal iam.Principal, request api.Request) (api.Request, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(request.Value, &fields) != nil {
		return request, ErrInvalid
	}
	rawDirs, hasDirs := fields["localDirectories"]
	if !hasDirs {
		return request, nil
	}
	var dirs []api.LocalDirectoryBinding
	if len(rawDirs) > 0 && string(rawDirs) != "null" {
		if json.Unmarshal(rawDirs, &dirs) != nil {
			return request, ErrInvalid
		}
	}
	resolved, err := a.resolveLocalDirectoryBindings(ctx, principal, dirs)
	if err != nil {
		return request, err
	}
	if resolved == nil {
		resolved = []api.LocalDirectoryBinding{}
	}
	encoded, err := json.Marshal(resolved)
	if err != nil {
		return request, ErrInvalid
	}
	fields["localDirectories"] = encoded
	request.Value, err = json.Marshal(fields)
	return request, err
}

func resolveLocalConnectorFailure(err error) error {
	switch {
	case errors.Is(err, localconnector.ErrOffline):
		return fmt.Errorf("本机 local-connector 当前离线，请提示用户在电脑上唤醒或启动 SkyBot 本机客户端后重试: %w", agentruntime.ErrRuntimeToolLocalConnectorUnavailable)
	case errors.Is(err, localconnector.ErrUnavailable):
		return fmt.Errorf("本机 local-connector 服务暂不可用，请确认客户端连接后重试: %w", agentruntime.ErrRuntimeToolLocalConnectorUnavailable)
	case errors.Is(err, localconnector.ErrUnsupportedMethod):
		return fmt.Errorf("本机 SkyBot 客户端版本过旧，不支持当前命令协议，请提示用户更新本机客户端后重试: %w", agentruntime.ErrRuntimeToolLocalConnectorUnavailable)
	case errors.Is(err, localconnector.ErrWorkstationMutuallyExcl):
		return fmt.Errorf("当前已处于完全体云电脑，本机 local-connector 已互斥停用: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	case errors.Is(err, localconnector.ErrForbiddenDirectory):
		return fmt.Errorf("路径或文件触及本机安全红线，已被 local-connector 拒绝: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	case errors.Is(err, localconnector.ErrJobConflict):
		return fmt.Errorf("同一工具调用的参数与已持久化的本机作业不一致，已拒绝重放: %w", agentruntime.ErrRuntimeToolLocalConnectorRejected)
	default:
		return err
	}
}
