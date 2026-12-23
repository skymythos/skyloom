package maasintegration

import (
	"context"
	"errors"
	"sort"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/credentialdelivery"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

// Reconcile 每轮重新读取平台账号；重启、外部登录开户、角色和状态变化均可补齐，
// 不依赖易丢失的内存事件。工作区成员关系不创建或停用平台账号。
func (s *Service) Reconcile(ctx context.Context) error {
	selected, err := s.reconciliationSelection(ctx)
	if err != nil || !selected.Selected {
		return err
	}
	users, err := s.users.ListUsers(ctx)
	if err != nil {
		return err
	}
	// 先处理平台管理员，保证空 MaaS 数据库由受信管理员完成初始化。
	sort.SliceStable(users, func(i, j int) bool { return users[i].CreatedAt.Before(users[j].CreatedAt) })
	admin, err := s.firstAdmin(ctx, users)
	if err != nil {
		return err
	}
	var failures []error
	if admin.SubjectID != "" {
		failures = append(failures, s.reconcileAdmin(identity.WithPrincipal(ctx, admin), selected.CredentialRevision))
	}
	for _, user := range users {
		if user.IsService() || user.ID == admin.SubjectID {
			continue
		}
		failures = append(failures, ignoreBusy(s.reconcileAccount(ctx, user.ID)))
	}
	return errors.Join(failures...)
}

func (s *Service) firstAdmin(ctx context.Context, users []identity.User) (identity.Principal, error) {
	for _, user := range users {
		if user.IsService() || user.Status != identity.UserActive {
			continue
		}
		principal, err := s.identities.ResolveActivePrincipal(ctx, user.ID)
		if err != nil {
			return identity.Principal{}, err
		}
		if principal.CanGovernTeam() {
			return principal, nil
		}
	}
	return identity.Principal{}, nil
}

func (s *Service) ensureGateway(ctx context.Context) error {
	err := s.gateways.CheckManagedGateway(ctx, GatewayID, s.config.GatewayURL)
	if !errors.Is(err, gateway.ErrNotFound) {
		return err
	}
	_, err = s.gateways.Save(ctx, gateway.SaveRequest{Gateway: gateway.Gateway{ID: GatewayID, Name: "内置 MaaS", Source: gateway.GatewaySourceCustom, BaseURL: s.config.GatewayURL, Models: map[string]gateway.Model{}}})
	if errors.Is(err, gateway.ErrRevisionConflict) {
		return s.gateways.CheckManagedGateway(ctx, GatewayID, s.config.GatewayURL)
	}
	return err
}

func (s *Service) reconcilePlatform(ctx context.Context) error {
	return s.locked(ctx, "platform", func(ctx context.Context) error {
		selected, err := s.selection(ctx)
		if err != nil {
			return err
		}
		if err = s.gateways.CheckManagedGateway(ctx, GatewayID, s.config.GatewayURL); err != nil {
			return s.platformFailure(ctx, selected.CredentialRevision, "gateway_conflict", err)
		}
		return s.deliverPlatformCredential(ctx, selected.CredentialRevision)
	})
}

func (s *Service) deliverPlatformCredential(ctx context.Context, revision uint64) error {
	code := "remote_unavailable"
	return credentialdelivery.Run(ctx, ctx, credentialdelivery.Workflow{
		Acquire: func(ctx context.Context) (credentialdelivery.Grant, bool, error) {
			key, err := s.remote.ensureCredential(ctx, "", true)
			return credentialdelivery.Grant{KeyID: key.KeyID, Secret: key.APIKey, Generation: key.Generation}, true, err
		},
		Deliver: func(ctx context.Context, grant credentialdelivery.Grant) (uint64, error) {
			code = "forbidden"
			adminCtx, err := s.adminContext(ctx)
			if err != nil {
				return 0, err
			}
			code = "credential_conflict"
			status, err := s.gateways.EnsureManagedPlatform(adminCtx, gateway.SetPlatformCredentialRequest{GatewayID: GatewayID, APIKey: grant.Secret, ExpectedRevision: revision}, s.config.GatewayURL)
			return status.Revision, err
		},
		Record: func(ctx context.Context, result credentialdelivery.Result) error {
			if result.Err != nil {
				return s.platformFailure(ctx, revision, code, result.Err)
			}
			if result.Receipt == nil {
				return nil
			}
			return s.store.SavePlatform(ctx, true, result.Receipt.CredentialRevision, "")
		},
	})
}

func (s *Service) platformFailure(ctx context.Context, revision uint64, code string, cause error) error {
	return errors.Join(cause, s.store.SavePlatform(ctx, false, revision, code))
}

func (s *Service) reconcileAccount(ctx context.Context, userID string) error {
	return s.locked(ctx, "account:"+userID, func(ctx context.Context) error {
		value, err := s.store.LoadAccount(ctx, userID)
		if err != nil {
			return err
		}
		request, err := s.memberRequest(ctx, userID)
		if err != nil {
			return err
		}
		if err = s.remote.ensureMember(ctx, request); err != nil {
			return s.accountFailure(ctx, value, "failed", "remote_unavailable", err)
		}
		if request.AccessStatus == "suspended" {
			value.State, value.Error = "suspended", ""
			return s.store.SaveAccount(ctx, value)
		}
		return s.deliverAccountCredential(ctx, value)
	})
}

func (s *Service) accountFailure(ctx context.Context, value account, state, code string, cause error) error {
	value.State, value.Error = state, code
	return errors.Join(cause, s.store.SaveAccount(ctx, value))
}

func (s *Service) memberRequest(ctx context.Context, userID string) (memberRequest, error) {
	user, err := s.users.FindUserByID(ctx, userID)
	if err != nil {
		return memberRequest{}, err
	}
	if user.IsService() {
		return memberRequest{}, ErrForbidden
	}
	value := memberRequest{ExternalID: user.ID, Issuer: s.config.Issuer, Subject: user.ID, Email: user.Email, Name: user.DisplayName, Role: "member", AccessStatus: "suspended"}
	if user.Status == identity.UserActive {
		principal, resolveErr := s.identities.ResolveActivePrincipal(ctx, userID)
		if resolveErr != nil {
			return memberRequest{}, resolveErr
		}
		value.AccessStatus = "active"
		if principal.CanGovernTeam() {
			value.Role = "admin"
		}
	}
	return value, nil
}
