package workspaceagent

import (
	"context"
	"maps"
	"strings"
)

// ExecutionPreferences 保存用户在指定工作区中最近使用的默认 Agent CLI、最近选择的全局模型及各 CLI 独立的兼容模型偏好。
type ExecutionPreferences struct {
	DefaultRuntimeID string              `json:"defaultRuntimeId,omitempty"`
	DefaultModelRef  *ModelRef           `json:"defaultModelRef,omitempty"`
	RuntimeModels    map[string]ModelRef `json:"runtimeModels,omitempty"`
	Revision         uint64              `json:"revision"`
}

// UpdateExecutionPreferencesRequest 描述局部更新用户工作区执行偏好的输入；支持设置或清空默认 CLI 与指定 CLI 槽位的模型。
type UpdateExecutionPreferencesRequest struct {
	WorkspaceID         string    `json:"workspaceId"`
	DefaultRuntimeID    string    `json:"defaultRuntimeId,omitempty"`
	ClearDefaultRuntime bool      `json:"clearDefaultRuntime,omitempty"`
	RuntimeID           string    `json:"runtimeId,omitempty"`
	ClearRuntimeModel   bool      `json:"clearRuntimeModel,omitempty"`
	ModelRef            *ModelRef `json:"modelRef,omitempty"`
}

// ExecutionPreferenceRepository 持久化按 (userID, workspaceID) 隔离的执行偏好；实现须保证并发写入的原子合并与深拷贝隔离。
type ExecutionPreferenceRepository interface {
	GetUserExecutionPreferences(context.Context, string, string) (ExecutionPreferences, error)
	UpdateUserExecutionPreferences(context.Context, string, UpdateExecutionPreferencesRequest) (ExecutionPreferences, error)
}

const (
	maxExecutionPreferenceFieldLength = 256
	// ProjectMainPreferenceKey 是项目主会话模型偏好的独立槽位键，不占用默认 CLI 标识。
	ProjectMainPreferenceKey = "project_main"
)

func validExecutionPreferenceScopeID(id string) bool {
	return id != "" && len(id) <= 128
}

func validExecutionPreferenceSlot(slot string) bool {
	return slot == ProjectMainPreferenceKey || validAgentRuntime(slot)
}

func normalizeExecutionPreferenceModelRef(ref *ModelRef) (*ModelRef, bool) {
	gatewayID := strings.TrimSpace(ref.GatewayID)
	model := strings.TrimSpace(ref.Model)
	if gatewayID == "" || model == "" || len(gatewayID) > maxExecutionPreferenceFieldLength || len(model) > maxExecutionPreferenceFieldLength {
		return nil, false
	}
	return &ModelRef{GatewayID: gatewayID, Model: model}, true
}

func normalizeDefaultRuntimeAction(req *UpdateExecutionPreferencesRequest) error {
	if req.ClearDefaultRuntime && req.DefaultRuntimeID != "" {
		return ErrInvalid
	}
	if req.DefaultRuntimeID != "" && !validAgentRuntime(req.DefaultRuntimeID) {
		return ErrInvalid
	}
	return nil
}

func touchesDefaultRuntime(req UpdateExecutionPreferencesRequest) bool {
	return req.DefaultRuntimeID != "" || req.ClearDefaultRuntime
}

func normalizeModelSlotAction(req *UpdateExecutionPreferencesRequest) error {
	if !req.ClearRuntimeModel && req.ModelRef == nil {
		if req.RuntimeID != "" {
			return ErrInvalid
		}
		return nil
	}
	if !validExecutionPreferenceSlot(req.RuntimeID) {
		return ErrInvalid
	}
	if req.RuntimeID == ProjectMainPreferenceKey && touchesDefaultRuntime(*req) {
		return ErrInvalid
	}
	if req.ClearRuntimeModel {
		if req.ModelRef != nil {
			return ErrInvalid
		}
		return nil
	}
	normalizedRef, ok := normalizeExecutionPreferenceModelRef(req.ModelRef)
	if !ok {
		return ErrInvalid
	}
	req.ModelRef = normalizedRef
	return nil
}

// normalizeUpdateExecutionPreferencesRequest 归一化并校验更新请求。
// 约束：至少指定一项默认 CLI 或模型槽位的设置/清空操作；
// 单独传递 runtimeId 而缺少 modelRef/clearRuntimeModel 返回 ErrInvalid；
// project_main 槽位不得携带或改写 defaultRuntimeId/clearDefaultRuntime。
func normalizeUpdateExecutionPreferencesRequest(userID string, request UpdateExecutionPreferencesRequest) (string, UpdateExecutionPreferencesRequest, error) {
	userID = strings.TrimSpace(userID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.DefaultRuntimeID = strings.TrimSpace(request.DefaultRuntimeID)
	request.RuntimeID = strings.TrimSpace(request.RuntimeID)
	if !validExecutionPreferenceScopeID(userID) || !validExecutionPreferenceScopeID(request.WorkspaceID) {
		return "", UpdateExecutionPreferencesRequest{}, ErrInvalid
	}
	if err := normalizeDefaultRuntimeAction(&request); err != nil {
		return "", UpdateExecutionPreferencesRequest{}, err
	}
	if err := normalizeModelSlotAction(&request); err != nil {
		return "", UpdateExecutionPreferencesRequest{}, err
	}
	if !touchesDefaultRuntime(request) && request.ModelRef == nil && !request.ClearRuntimeModel {
		return "", UpdateExecutionPreferencesRequest{}, ErrInvalid
	}
	return userID, request, nil
}

func cloneExecutionPreferences(value ExecutionPreferences) ExecutionPreferences {
	out := ExecutionPreferences{
		DefaultRuntimeID: value.DefaultRuntimeID,
		Revision:         value.Revision,
	}
	if value.DefaultModelRef != nil {
		copied := *value.DefaultModelRef
		out.DefaultModelRef = &copied
	}
	if len(value.RuntimeModels) > 0 {
		out.RuntimeModels = maps.Clone(value.RuntimeModels)
	}
	return out
}
