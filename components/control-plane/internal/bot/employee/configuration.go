package employee

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

type Definition struct {
	EmployeeID    string        `json:"employeeId"`
	DisplayName   string        `json:"displayName"`
	Configuration Configuration `json:"configuration"`
}

type SaveRequest struct {
	EmployeeID       string        `json:"employeeId,omitempty"`
	ExpectedRevision uint64        `json:"expectedRevision"`
	DisplayName      string        `json:"displayName"`
	Configuration    Configuration `json:"configuration"`
	ExecutionScope
}

func validateConfiguration(name string, configuration Configuration) error {
	if name == "" || name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > 120 || strings.TrimSpace(configuration.Instructions) == "" || len(configuration.Instructions) > 64<<10 || len(configuration.Responsibility) > 4000 {
		return ErrInvalid
	}
	if model := configuration.DefaultModel; model != nil && (strings.TrimSpace(model.GatewayID) == "" || strings.TrimSpace(model.Model) == "") {
		return ErrInvalid
	}
	if mcpassetpolicy.ValidateBindings(configuration.MCPToolPolicies, selectedMCPs(configuration.Capabilities)) != nil {
		return ErrInvalid
	}
	if err := validateKnowledgeBaseIDs(configuration.KnowledgeBaseIDs); err != nil {
		return ErrInvalid
	}
	return validateCapabilities(configuration.Capabilities)
}

func validateKnowledgeBaseIDs(ids []string) error {
	if len(ids) > 32 {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || len(trimmed) > 256 || trimmed != raw || seen[trimmed] {
			return ErrInvalid
		}
		seen[trimmed] = true
	}
	return nil
}

func savedKnowledgeBaseIDs(current *Configuration, next Configuration) []string {
	if next.KnowledgeBaseIDs != nil {
		if len(next.KnowledgeBaseIDs) == 0 {
			return nil
		}
		return slices.Clone(next.KnowledgeBaseIDs)
	}
	if current == nil || len(current.KnowledgeBaseIDs) == 0 {
		return nil
	}
	return slices.Clone(current.KnowledgeBaseIDs)
}

func selectedMCPs(refs []CapabilityRef) map[string]bool {
	selected := make(map[string]bool)
	for _, ref := range refs {
		if ref.Kind == "mcp" {
			selected[mcpassetpolicy.BindingKey(ref.AssetID, ref.Name, ref.Version)] = true
		}
	}
	return selected
}

func savedToolPolicies(current *Configuration, next Configuration) map[string]map[string]string {
	if next.MCPToolPolicies != nil || current == nil {
		return mcpassetpolicy.CloneBindings(next.MCPToolPolicies)
	}
	result := mcpassetpolicy.CloneBindings(current.MCPToolPolicies)
	selected := selectedMCPs(next.Capabilities)
	for key := range result {
		if !selected[key] {
			delete(result, key)
		}
	}
	return result
}

func validateCapabilities(refs []CapabilityRef) error {
	seen := map[string]bool{}
	for _, ref := range refs {
		key := ref.Kind + ":" + ref.Name
		if (ref.Kind != "skill" && ref.Kind != "mcp") || strings.TrimSpace(ref.Name) == "" || ref.Version == "" || ref.Digest == "" || seen[key] {
			return ErrInvalid
		}
		if ref.CredentialMode != "" {
			if ref.Kind != "mcp" || (ref.CredentialMode != "workspace" && ref.CredentialMode != "obo" && ref.CredentialMode != "bot") {
				return ErrInvalid
			}
		}
		seen[key] = true
	}
	return nil
}

// Save 原子替换可维护员工的当前配置；修订号仅防止并发覆盖，不创建可管理的历史版本。
// 新建时显式传入可写 Workspace 才建立共享定义归属；未传 Workspace 保持 owner 私有兼容语义。
func (s *Service) Save(ctx context.Context, p iam.Principal, key string, request SaveRequest) (View, error) {
	value, err := s.saveConfiguration(ctx, p, key, request)
	if err != nil {
		return View{}, err
	}
	if _, err = s.syncCurrentDefinition(ctx, p, value); err != nil {
		return View{}, err
	}
	return s.Get(ctx, p, value.EmployeeID, request.ExecutionScope)
}

// saveConfiguration 只提交配置和幂等回执；调用方在完整命令提交后同步当前市场定义。
// 就绪投影留给需要展示的调用方，避免执行环境依赖阻断配置保存。
func (s *Service) saveConfiguration(ctx context.Context, p iam.Principal, key string, request SaveRequest) (Instance, error) {
	lockOwner, err := s.saveLockOwner(ctx, p, request)
	if err != nil {
		return Instance{}, err
	}
	run := func(tx Transaction) (Instance, error) {
		value, err := s.configurationTarget(tx, p, lockOwner, request)
		if err != nil {
			return Instance{}, err
		}
		configuration := request.Configuration
		configuration.MCPToolPolicies = savedToolPolicies(value.Configuration, configuration)
		configuration.KnowledgeBaseIDs = savedKnowledgeBaseIDs(value.Configuration, configuration)
		if configuration.Capabilities == nil {
			configuration.Capabilities = []CapabilityRef{}
		}
		value.DisplayName, value.Configuration, value.LastEditorUserID, value.UpdatedAt = request.DisplayName, &configuration, p.SubjectID, s.now().UTC()
		return value, tx.Save(value)
	}
	var input any = request
	if request.Configuration.MCPToolPolicies != nil && len(request.Configuration.MCPToolPolicies) == 0 {
		input = struct {
			SaveRequest
			ResetToolPolicies bool
		}{request, true}
	}
	return s.commandFor(ctx, p, lockOwner, key, "save", callerSalt(p, lockOwner), input, run)
}

// syncCurrentDefinition 让旧 Workspace 员工在下一次显式保存时补齐市场定义，不在查询中写入。
func (s *Service) syncCurrentDefinition(ctx context.Context, p iam.Principal, value Instance) (Instance, error) {
	publisher, configured := s.sharePublisher.(CurrentDefinitionPublisher)
	if !configured || value.AuthoringWorkspaceID == "" {
		return value, nil
	}
	store, ok := s.store.(ShareStore)
	if !ok {
		return Instance{}, ErrUnavailable
	}
	for range 3 {
		current, err := s.syncDefinitionOnce(ctx, p, value.EmployeeID, publisher, store)
		if !errors.Is(err, ErrRevisionConflict) {
			return current, err
		}
	}
	return Instance{}, ErrRevisionConflict
}

func (s *Service) syncDefinitionOnce(ctx context.Context, p iam.Principal, id string, publisher CurrentDefinitionPublisher, store ShareStore) (Instance, error) {
	current, err := s.getVisible(ctx, p, id)
	if err != nil {
		return Instance{}, err
	}
	if !canMaintain(p, current) {
		return Instance{}, employeeDefinitionDenied(current)
	}
	if current.Lifecycle != Active {
		return Instance{}, ErrInvalid
	}
	result, err := publisher.SaveEmployeeDefinition(ctx, p, current)
	if err != nil {
		return Instance{}, err
	}
	if err = store.SaveShare(ctx, current.OwnerUserID, current.EmployeeID, result.AssetID, result.Version, current.Revision, current.Revision, p.SubjectID); err != nil {
		return Instance{}, err
	}
	current.ShareAssetID, current.ShareVersion, current.ShareEmployeeRevision = result.AssetID, result.Version, current.Revision
	return current, nil
}

// saveLockOwner 校验调用者、配置格式与共享定义维护权，返回事务锁定的实例 owner。
func (s *Service) saveLockOwner(ctx context.Context, p iam.Principal, request SaveRequest) (string, error) {
	if err := s.access(p, request.ExecutionScope); err != nil {
		return "", err
	}
	if err := validateConfiguration(request.DisplayName, request.Configuration); err != nil {
		return "", err
	}
	if request.EmployeeID == "" {
		if request.WorkspaceID != "" && !p.CanWriteWorkspace(request.WorkspaceID) {
			return "", ErrForbidden
		}
		return p.SubjectID, nil
	}
	current, err := s.getVisible(ctx, p, request.EmployeeID)
	if err != nil {
		return "", err
	}
	if current.Kind != Professional || current.Lifecycle != Active {
		return "", ErrInvalid
	}
	if !canMaintain(p, current) {
		return "", employeeDefinitionDenied(current)
	}
	return current.OwnerUserID, nil
}

// callerSalt 只对共享维护加入调用者；owner 自己的既有幂等回执保持原指纹。
func callerSalt(p iam.Principal, lockOwner string) string {
	if p.SubjectID != lockOwner {
		return p.SubjectID
	}
	return ""
}

// employeeDefinitionDenied 区分只读实例与无维护权限，便于 HTTP 返回稳定错误码。
func employeeDefinitionDenied(value Instance) error {
	if value.ReadOnly {
		return ErrReadOnly
	}
	return ErrForbidden
}

func (s *Service) configurationTarget(tx Transaction, p iam.Principal, owner string, request SaveRequest) (Instance, error) {
	if request.EmployeeID == "" {
		if request.ExpectedRevision != 0 {
			return Instance{}, ErrInvalid
		}
		now := s.now().UTC()
		value := Instance{EmployeeID: uuid.NewString(), OwnerUserID: owner, Kind: Professional, Lifecycle: Active, Revision: 1, AuthorUserID: p.SubjectID, LastEditorUserID: p.SubjectID, CreatedAt: now}
		if request.WorkspaceID != "" {
			value.AuthoringWorkspaceID = request.WorkspaceID
		}
		return value, nil
	}
	value, err := tx.Get(request.EmployeeID)
	if err != nil {
		return Instance{}, err
	}
	if !canMaintain(p, value) {
		return Instance{}, employeeDefinitionDenied(value)
	}
	if value.Revision != request.ExpectedRevision {
		return Instance{}, ErrRevisionConflict
	}
	value.Revision++
	return value, nil
}

func (s *Service) Definition(ctx context.Context, p iam.Principal, id string, scope ExecutionScope) (Definition, error) {
	if err := s.access(p, scope); err != nil {
		return Definition{}, err
	}
	value, err := s.getVisible(ctx, p, id)
	if err != nil {
		return Definition{}, err
	}
	configuration := value.Configuration
	if value.Kind == Root {
		configuration = &Configuration{Instructions: s.rootInstructions, Capabilities: []CapabilityRef{}}
	}
	if configuration == nil || strings.TrimSpace(configuration.Instructions) == "" {
		return Definition{}, ErrUnavailable
	}
	return Definition{EmployeeID: value.EmployeeID, DisplayName: value.DisplayName, Configuration: *configuration}, nil
}

// Snapshot 核对本人和启用状态，读取即将执行的完整当前配置。
func (s *Service) Snapshot(ctx context.Context, p iam.Principal, id string, scope ExecutionScope) (Instance, error) {
	if err := s.access(p, scope); err != nil {
		return Instance{}, err
	}
	value, err := s.getVisible(ctx, p, id)
	if err != nil {
		return Instance{}, err
	}
	if value.Kind != Professional || value.Lifecycle != Active || value.Configuration == nil {
		return Instance{}, ErrNotReady
	}
	return value, nil
}

func (s *Service) ManagedAgentSource(ctx context.Context, p iam.Principal, workspaceID, employeeID string) (Instance, error) {
	if workspaceID == "" || !p.CanWriteWorkspace(workspaceID) {
		return Instance{}, ErrForbidden
	}
	if err := s.access(p, ExecutionScope{WorkspaceID: workspaceID}); err != nil {
		return Instance{}, err
	}
	value, err := s.getVisible(ctx, p, employeeID)
	if err != nil {
		return Instance{}, err
	}
	if !supportsManagedAgentImport(value, p, workspaceID) {
		return Instance{}, ErrForbidden
	}
	return value, nil
}

func supportsManagedAgentImport(value Instance, p iam.Principal, workspaceID string) bool {
	if value.Kind != Professional || value.Lifecycle != Active || value.Configuration == nil {
		return false
	}
	if value.OwnerUserID == p.SubjectID {
		return value.AuthoringWorkspaceID == "" || value.AuthoringWorkspaceID == workspaceID
	}
	return value.AuthoringWorkspaceID == workspaceID && !value.ReadOnly && p.CanWriteWorkspace(workspaceID)
}

// ExecutionReference 标识本次配置快照，供现有执行内核定位；员工不绑定或管理该快照。
func (value Instance) ExecutionReference() ExecutionReference {
	raw, _ := json.Marshal(value.Configuration)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	return ExecutionReference{AssetID: value.EmployeeID, ReleaseID: "snapshot-" + digest, Version: "current", Digest: "sha256:" + digest}
}
