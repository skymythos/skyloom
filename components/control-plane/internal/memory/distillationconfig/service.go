// Package distillationconfig 管理原生记忆提炼启停与作业状态。
// 模型与凭据由控制面平台模型配置统一解析，不保留独立外部提炼服务路径。
package distillationconfig

import (
	"context"
	"errors"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

var (
	ErrForbidden        = errors.New("memory distillation forbidden")
	ErrInvalid          = errors.New("invalid memory distillation configuration")
	ErrRevisionConflict = errors.New("memory distillation revision conflict")
)

type Configuration struct {
	Enabled   bool       `json:"enabled"`
	Revision  uint64     `json:"revision"`
	UpdatedBy string     `json:"updatedBy,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

type SaveRequest struct {
	Enabled          bool   `json:"enabled"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type Overview struct {
	Configuration
	Source     string `json:"source"`
	Status     string `json:"status"`
	StatusCode string `json:"statusCode,omitempty"`
}

// 未保存配置返回 revision=0，首次启动默认启用；保存的暂停设置跨重启保留。
type Repository interface {
	Load(context.Context) (Configuration, error)
	Save(context.Context, Configuration, uint64) (Configuration, error)
}

type Service struct {
	repository      Repository
	personal        personalmemory.Service
	runtimeDisabled bool
}

func New(repository Repository, personal personalmemory.Service) (*Service, error) {
	if repository == nil || personal == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, personal: personal}, nil
}

// Enabled 供后台任务在领取前检查开关；关闭时保持 outbox 和重试预算不变。
func (s *Service) Enabled(ctx context.Context) (bool, error) {
	config, err := s.repository.Load(ctx)
	if err != nil {
		return false, err
	}
	config = effective(config)
	return config.Enabled && s.runtimeAvailable(), nil
}

func (s *Service) Get(ctx context.Context, principal iam.Principal) (Overview, error) {
	if !CanConfigureContext(ctx, principal) {
		return Overview{}, ErrForbidden
	}
	config, err := s.repository.Load(ctx)
	if err != nil {
		return Overview{}, err
	}
	return s.overview(ctx, config)
}

func (s *Service) Save(ctx context.Context, principal iam.Principal, request SaveRequest) (Overview, error) {
	if !CanConfigureContext(ctx, principal) {
		return Overview{}, ErrForbidden
	}
	now := time.Now().UTC()
	config, err := s.repository.Save(ctx, Configuration{Enabled: request.Enabled, Revision: request.ExpectedRevision + 1, UpdatedBy: principal.SubjectID, UpdatedAt: &now}, request.ExpectedRevision)
	if err != nil {
		return Overview{}, err
	}
	return s.overview(ctx, config)
}

// CanConfigureContext 允许活跃的平台管理员，或经传输层 RBAC 验证持有 platform.capabilities:manage 授权的主体。
func CanConfigureContext(ctx context.Context, principal iam.Principal) bool {
	if CanConfigure(principal) {
		return true
	}
	if strings.TrimSpace(principal.SubjectID) == "" || principal.Status != iam.UserActive {
		return false
	}
	return iam.HasAuthorizerGrant(ctx, iam.GrantPlatformCapabilitiesManage, "")
}

// CanConfigure 仅允许活跃的平台管理员管理提炼配置。
// 不使用 HasRole 的旧角色兼容映射，避免将 Operations 视为管理员。
func CanConfigure(principal iam.Principal) bool {
	if strings.TrimSpace(principal.SubjectID) == "" || principal.Status != iam.UserActive {
		return false
	}
	if principal.PlatformRole != "" {
		return principal.PlatformRole == iam.PlatformRoleAdmin
	}
	for _, role := range principal.Roles {
		if role == iam.RolePlatformAdmin || role == iam.RoleSystemAdmin {
			return true
		}
	}
	return false
}

func effective(config Configuration) Configuration {
	if config.Revision == 0 {
		config.Enabled = true
	}
	return config
}

func (s *Service) overview(_ context.Context, config Configuration) (Overview, error) {
	config = effective(config)
	value := Overview{Configuration: config, Source: "native", Status: "ready"}
	if !s.runtimeAvailable() {
		value.Status, value.StatusCode = "disabled", "runtime_disabled"
	} else if !config.Enabled {
		value.Status = "disabled"
	}

	return value, nil
}

// SetSourceLoader 在启动后台循环前绑定来源读取器；正文只在单次提炼内存中存在。
func (s *Service) SetSourceLoader(loader personalmemory.SourceLoader) error {
	if loader == nil {
		return ErrInvalid
	}
	return personalmemory.SetSourceLoader(s.personal, loader)
}

// SetRuntimeEnabled 在启动后台循环前绑定部署开关；false 保留队列与持久配置。
// 调用方通过 Enabled 组合持久开关，运行时禁用不能被管理员保存 true 绕过。
func (s *Service) SetRuntimeEnabled(enabled bool) {
	s.runtimeDisabled = !enabled
}

func (s *Service) runtimeAvailable() bool {
	return !s.runtimeDisabled
}
