package maasintegration

import (
	"context"
	"errors"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

var errBusy = errors.New("MaaS reconciliation already running")

// Service 持有交付回执，不接管模型或工作区管理。先 ensure 远端再写本地加密存储，
// 以同一远端 Key 的幂等重放恢复响应丢失或回执写入失败。
type Service struct {
	config     Config
	store      store
	users      identity.Repository
	identities *identity.Service
	gateways   *gateway.Registry
	remote     *managementClient
	workers    chan struct{}
}

func NewService(config Config, persistence *PostgresStore, users identity.Repository, identities *identity.Service, gateways *gateway.Registry) (*Service, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	if config.Enabled && (persistence == nil || users == nil || identities == nil || gateways == nil) {
		return nil, ErrInvalid
	}
	service := &Service{config: config, users: users, identities: identities, gateways: gateways, workers: make(chan struct{}, 2)}
	if persistence != nil {
		service.store = persistence
	}
	if config.Enabled {
		service.remote = newManagementClient(config)
	}
	return service, nil
}

func (s *Service) adminContext(ctx context.Context) (context.Context, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || s.identities == nil {
		return ctx, ErrForbidden
	}
	current, err := s.identities.ResolveActivePrincipal(ctx, principal.SubjectID)
	if err != nil || !current.CanGovernTeam() || current.IsService() {
		return ctx, ErrForbidden
	}
	return identity.WithPrincipal(ctx, current), nil
}

// Platform 查询当前部署健康，查询本身不选择服务或创建账号。
func (s *Service) Platform(ctx context.Context) (PlatformStatus, error) {
	admin, err := s.adminContext(ctx)
	if err != nil {
		return PlatformStatus{}, err
	}
	current, err := s.selection(ctx)
	if err != nil {
		return PlatformStatus{}, err
	}
	result := PlatformStatus{Selected: current.Selected, Ready: current.Ready, ConsoleURL: s.config.ConsoleURL, GatewayID: GatewayID, Revision: current.Revision, Error: current.Error}
	if !s.config.Enabled {
		result.Ready = false
		return result, nil
	}
	if !s.deploymentAvailable(ctx) {
		result.Ready, result.Error = false, "unavailable"
		return result, nil
	}
	result.DeploymentAvailable = true
	if current.Selected && current.Binding != s.config.binding() {
		result.Ready, result.Error = false, "configuration_changed"
		return result, nil
	}
	if result.Ready && !s.platformCredentialCurrent(admin, current.CredentialRevision) {
		result.Ready, result.Error = false, "credential_conflict"
	}
	return result, nil
}

// Select 先持久提交管理员选择，再由后台幂等对账。
// 远端随后不可用时保持已选择，下一轮可恢复，不把入队等同于准备完成。
func (s *Service) Select(ctx context.Context, request SelectRequest) (PlatformStatus, error) {
	admin, err := s.adminContext(ctx)
	if err != nil {
		return PlatformStatus{}, err
	}
	if !s.config.Enabled {
		return PlatformStatus{}, ErrUnavailable
	}
	if err = s.remote.capabilities(ctx); err != nil {
		return PlatformStatus{}, err
	}
	current, err := s.selection(ctx)
	if err != nil {
		return PlatformStatus{}, err
	}
	if current.Selected {
		if current.Binding != s.config.binding() {
			return PlatformStatus{}, ErrConflict
		}
		return s.Platform(admin)
	}
	if err = s.requireNewGateway(admin); err != nil {
		return PlatformStatus{}, err
	}
	if err = s.selectGateway(admin, request.ExpectedRevision); err != nil {
		return PlatformStatus{}, err
	}
	return s.Platform(admin)
}

func (s *Service) selection(ctx context.Context) (selection, error) {
	if s.store == nil {
		return selection{}, nil
	}
	return s.store.LoadSelection(ctx)
}

func (s *Service) currentUser(ctx context.Context) (identity.User, error) {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || s.users == nil {
		return identity.User{}, ErrForbidden
	}
	user, err := s.users.FindUserByID(ctx, principal.SubjectID)
	if err != nil || user.Status != identity.UserActive || user.IsService() {
		return identity.User{}, ErrForbidden
	}
	return user, nil
}

// Account 仅返回当前人类账号的交付状态，不返回密钥或其他账号信息。
func (s *Service) Account(ctx context.Context) (AccountStatus, error) {
	user, err := s.currentUser(ctx)
	if err != nil {
		return AccountStatus{}, err
	}
	current, err := s.selection(ctx)
	if err != nil {
		return AccountStatus{}, err
	}
	result := AccountStatus{Selected: current.Selected, State: "unselected", ConsoleURL: s.config.ConsoleURL, GatewayID: GatewayID}
	if !current.Selected {
		return result, nil
	}
	value, err := s.store.LoadAccount(ctx, user.ID)
	if err != nil {
		return AccountStatus{}, err
	}
	result.State, result.Error = value.State, value.Error
	if !value.UpdatedAt.IsZero() {
		result.UpdatedAt = &value.UpdatedAt
	}
	if !s.config.Enabled || current.Binding != s.config.binding() {
		result.State, result.Error = "failed", "unavailable"
		return result, nil
	}
	if result.State == "ready" && !s.personalCredentialCurrent(ctx, value.CredentialRevision) {
		result.State, result.Error = "conflict", "credential_conflict"
	}
	return result, nil
}

func (s *Service) Retry(ctx context.Context) (AccountStatus, error) {
	user, err := s.currentUser(ctx)
	if err != nil {
		return AccountStatus{}, err
	}
	selected, err := s.selection(ctx)
	if err != nil {
		return AccountStatus{}, err
	}
	if !selected.Selected || !s.config.Enabled {
		return s.Account(ctx)
	}
	if selected.Binding != s.config.binding() {
		return AccountStatus{}, ErrConflict
	}
	err = s.reconcileAccount(ctx, user.ID)
	if err != nil && !errors.Is(err, errBusy) {
		return AccountStatus{}, err
	}
	return s.Account(ctx)
}

// Run 由 bootstrap 监督；取消同时结束远端请求和周期循环。
func (s *Service) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	if !s.config.Enabled {
		return
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) locked(ctx context.Context, key string, action func(context.Context) error) error {
	select {
	case s.workers <- struct{}{}:
		defer func() { <-s.workers }()
	default:
		return errBusy
	}
	return s.store.WithLock(ctx, key, action)
}
