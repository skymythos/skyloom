package employee

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"strings"
	"time"
	"unicode/utf8"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

// Copy 将可见员工复制到当前 Workspace，强制改名，冻结其可见工作与经验并保留来源引用；原始实例不被改写。
func (s *Service) Copy(ctx context.Context, p iam.Principal, key string, r CopyRequest) (View, error) {
	name, err := s.copyTarget(ctx, p, r)
	if err != nil {
		return View{}, err
	}
	source, err := s.getVisible(ctx, p, r.SourceEmployeeID)
	if err != nil {
		return View{}, err
	}
	if source.Kind != Professional || strings.EqualFold(name, source.DisplayName) {
		return View{}, ErrInvalid
	}
	if s.learningCopier == nil {
		return View{}, ErrUnavailable
	}
	var value Instance
	value, err = s.command(ctx, p, key, "copy", r, func(tx Transaction) (Instance, error) {
		instance := copyEmployee(p.SubjectID, name, source, r.WorkspaceID, s.now().UTC())
		return instance, tx.Save(instance)
	})
	if err != nil {
		return View{}, err
	}
	// 员工行先落盘再复制可见工作与经验；重复请求由命令回执复用同一员工，学习复制自身幂等。
	if err = s.learningCopier.CopyLearning(ctx, p, source.EmployeeID, value.EmployeeID); err != nil {
		return View{}, err
	}
	return s.Get(ctx, p, value.EmployeeID, r.ExecutionScope)
}

// copyTarget 校验目标 Workspace 写权限和强制改名，返回已规范化的名称。
func (s *Service) copyTarget(ctx context.Context, p iam.Principal, r CopyRequest) (string, error) {
	if err := s.access(p, r.ExecutionScope); err != nil {
		return "", err
	}
	name := strings.TrimSpace(r.DisplayName)
	if strings.TrimSpace(r.SourceEmployeeID) == "" || name == "" || name != r.DisplayName || utf8.RuneCountInString(name) > 120 || r.WorkspaceID == "" {
		return "", ErrInvalid
	}
	if !p.CanWriteWorkspace(r.WorkspaceID) {
		return "", ErrForbidden
	}
	return name, nil
}

// copyEmployee 生成独立实例；配置深拷贝并写来源字段，工作与经验由 LearningCopier 另行冻结。
func copyEmployee(owner, name string, source Instance, workspace string, now time.Time) Instance {
	configuration := Configuration{}
	if source.Configuration != nil {
		configuration = *source.Configuration
		configuration.MCPToolPolicies = mcpassetpolicy.CloneBindings(source.Configuration.MCPToolPolicies)
		configuration.Capabilities = append([]CapabilityRef(nil), source.Configuration.Capabilities...)
		configuration.Roles = append([]string(nil), source.Configuration.Roles...)
		if source.Configuration.DefaultModel != nil {
			model := *source.Configuration.DefaultModel
			configuration.DefaultModel = &model
		}
	}
	value := Instance{
		EmployeeID: uuid.NewString(), OwnerUserID: owner, Kind: Professional, DisplayName: name,
		AvatarPreset: source.AvatarPreset, Lifecycle: Active, Revision: 1, Configuration: &configuration,
		AuthoringWorkspaceID: workspace, AuthorUserID: owner, LastEditorUserID: owner,
		SourceEmployeeID: source.EmployeeID, SourceAssetID: source.SourceAssetID, SourceVersion: source.SourceVersion,
		SourceWorkspaceID: source.SourceWorkspaceID, CreatedAt: now, UpdatedAt: now,
	}
	if value.SourceWorkspaceID == "" {
		value.SourceWorkspaceID = source.AuthoringWorkspaceID
	}
	if value.SourceAssetID == "" {
		value.SourceAssetID = source.TemplateID
	}
	return value
}

// Share 发布员工当前定义为 Market Agent；版本由发布端口从现有 release 自动选择。
func (s *Service) Share(ctx context.Context, p iam.Principal, key string, request ShareRequest) (ShareResult, error) {
	current, err := s.shareTarget(ctx, p, request)
	if err != nil {
		return ShareResult{}, err
	}
	if s.sharePublisher == nil {
		return ShareResult{}, ErrUnavailable
	}
	request.WorkspaceID = current.AuthoringWorkspaceID
	result, err := s.sharePublisher.ShareEmployee(ctx, p, current, request)
	if err != nil {
		return ShareResult{}, err
	}
	// 共享只更新发布指针；不推进配置 revision，避免已有培养草稿因共享而失效。
	if store, ok := s.store.(ShareStore); ok {
		return result, store.SaveShare(ctx, current.OwnerUserID, current.EmployeeID, result.AssetID, result.Version, current.Revision, request.ExpectedRevision, p.SubjectID)
	}
	return result, s.saveShareLegacy(ctx, p, current.OwnerUserID, key, request, result)
}

// shareTarget 校验维护权、归属 Workspace 和配置修订号，返回待发布实例。
func (s *Service) shareTarget(ctx context.Context, p iam.Principal, request ShareRequest) (Instance, error) {
	if err := s.access(p, request.ExecutionScope); err != nil {
		return Instance{}, err
	}
	if !validShareRequest(request) {
		return Instance{}, ErrInvalid
	}
	current, err := s.getVisible(ctx, p, request.EmployeeID)
	if err != nil {
		return Instance{}, err
	}
	if !shareable(current) {
		return Instance{}, ErrInvalid
	}
	if !canMaintain(p, current) {
		return Instance{}, employeeDefinitionDenied(current)
	}
	if !shareWorkspaceAllows(current, request) {
		return Instance{}, ErrForbidden
	}
	if current.Revision != request.ExpectedRevision {
		return Instance{}, ErrRevisionConflict
	}
	return current, nil
}

func validShareRequest(request ShareRequest) bool {
	return request.EmployeeID != "" && request.ExpectedRevision != 0 && (request.Scope == "workspace" || request.Scope == "public")
}

func shareable(value Instance) bool {
	return value.Kind == Professional && value.Lifecycle == Active && value.Configuration != nil
}

func shareWorkspaceAllows(value Instance, request ShareRequest) bool {
	if value.AuthoringWorkspaceID == "" {
		return false
	}
	return request.WorkspaceID == "" || request.WorkspaceID == value.AuthoringWorkspaceID
}

// saveShareLegacy 为只实现 Store 的测试替身保留旧路径；真实存储走 SaveShare。
func (s *Service) saveShareLegacy(ctx context.Context, p iam.Principal, owner, key string, request ShareRequest, result ShareResult) error {
	_, err := s.commandAs(ctx, p, owner, key, "share", request, func(tx Transaction) (Instance, error) {
		value, err := tx.Get(request.EmployeeID)
		if err != nil {
			return Instance{}, err
		}
		if value.Revision != request.ExpectedRevision {
			return Instance{}, ErrRevisionConflict
		}
		value.ShareAssetID, value.ShareVersion, value.ShareEmployeeRevision = result.AssetID, result.Version, value.Revision
		value.Revision++
		value.LastEditorUserID = p.SubjectID
		value.UpdatedAt = s.now().UTC()
		return value, tx.Save(value)
	})
	return err
}
