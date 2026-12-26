package group

import (
	"context"
	"fmt"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

func (s *Service) daemonToken(r Record) string {
	if s == nil || len(s.cfg.DaemonTokenKey) < 32 {
		return ""
	}
	return sandboxtoken.DeriveDaemonToken(s.cfg.DaemonTokenKey, "group", r.EnvironmentID, max(r.Generation, 1))
}

// Acquire 为有效平台群成员确保实例可用并创建持久租约；只有成功就绪后才认领群管理员。
func (s *Service) Acquire(ctx context.Context, groupID, userID string) (Access, error) {
	var access Access
	if groupID == "" || userID == "" {
		return access, ErrInvalid
	}
	err := s.withGroup(ctx, groupID, func(ctx context.Context, session Session) error {
		var err error
		access, err = s.acquireMember(ctx, session, groupID, userID)
		return err
	})
	return access, err
}

func (s *Service) acquireMember(ctx context.Context, session Session, groupID, userID string) (Access, error) {
	record, err := s.memberEnvironment(ctx, session, groupID, userID)
	if err != nil {
		return Access{}, err
	}
	status, err := s.ensureRunning(ctx, session, &record)
	if err != nil {
		return Access{}, err
	}
	if !ready(status) {
		return Access{}, ErrNotReady
	}
	if err = s.cfg.Authorization.ClaimAdministrator(ctx, groupID, userID); err != nil {
		return Access{}, err
	}
	leaseID, err := newLeaseID()
	if err != nil {
		return Access{}, err
	}
	if record.Leases == nil {
		record.Leases = map[string]Lease{}
	}
	record.LastActivityAt = s.cfg.Now()
	lease := Lease{UserID: userID, ExpiresAt: record.LastActivityAt.Add(s.cfg.LeaseTTL)}
	record.Leases[leaseID] = lease
	if err = session.Save(ctx, record); err != nil {
		return Access{}, err
	}
	access := s.access(record, status)
	access.LeaseID, access.LeaseExpiresAt = leaseID, lease.ExpiresAt
	return access, nil
}

// Ensure 与 Acquire 相同，返回的租约由调用者续租并释放。
func (s *Service) Ensure(ctx context.Context, groupID, userID string) (Access, error) {
	return s.Acquire(ctx, groupID, userID)
}

func (s *Service) ensureRunning(ctx context.Context, session Session, r *Record) (sandbox.Status, error) {
	if err := s.fence(ctx, *r); err != nil {
		return sandbox.Status{}, err
	}
	if r.State == Stopping {
		if err := s.finishStop(ctx, session, r); err != nil {
			return sandbox.Status{}, err
		}
	}
	if r.State == Provisioning {
		return s.provision(ctx, session, r)
	}
	if err := s.verifyWorkspace(ctx, *r); err != nil {
		return sandbox.Status{}, err
	}
	if r.State == Sleeping {
		r.State = Starting
		if err := session.Save(ctx, *r); err != nil {
			return sandbox.Status{}, err
		}
	}
	return s.startRuntime(ctx, session, r)
}

func (s *Service) startRuntime(ctx context.Context, session Session, r *Record) (sandbox.Status, error) {
	// Start 幂等；Starting checkpoint 让监督器修复启动结果不确定的窗口。
	wokenFromCheckpoint, err := s.wakeOrStart(ctx, r)
	if err != nil {
		return sandbox.Status{}, err
	}
	if wokenFromCheckpoint {
		r.RestoreEpoch++
		if err = session.Save(ctx, *r); err != nil {
			return sandbox.Status{}, err
		}
	}
	status, err := s.cfg.Provider.Get(ctx, r.Handle)
	if err != nil || !ready(status) {
		return status, err
	}
	if err := s.finishWakePostRestore(ctx, session, r, status); err != nil {
		return sandbox.Status{}, err
	}
	if r.State == Starting {
		r.State = Running
		r.Hibernated = false
		err = session.Save(ctx, *r)
	}
	return status, err
}

func (s *Service) finishWakePostRestore(ctx context.Context, session Session, r *Record, status sandbox.Status) error {
	if !r.Hibernated {
		return nil
	}
	if err := s.notifyPostRestore(ctx, *r, status); err != nil {
		return err
	}
	r.Hibernated = false
	if r.State == Starting {
		return nil
	}
	return session.Save(ctx, *r)
}

func (s *Service) provision(ctx context.Context, session Session, r *Record) (sandbox.Status, error) {
	if err := s.fence(ctx, *r); err != nil {
		return sandbox.Status{}, err
	}
	if err := s.ensureVolume(ctx, session, r); err != nil {
		return sandbox.Status{}, err
	}
	if err := s.ensureHandle(ctx, session, r); err != nil {
		return sandbox.Status{}, err
	}
	status, err := s.cfg.Provider.Get(ctx, r.Handle)
	if err != nil {
		return status, err
	}
	if ready(status) {
		r.State = Running
		if err = session.Save(ctx, *r); err != nil {
			return status, err
		}
	}
	return status, nil
}

func (s *Service) verifyWorkspace(ctx context.Context, r Record) error {
	status, err := s.workspaces.GetPersistentWorkspace(ctx, r.Workspace.Reference)
	if err != nil {
		return err
	}
	if !status.Ready || status.Identity != r.Workspace.Identity {
		return fmt.Errorf("group persistent workspace identity or readiness changed")
	}
	return nil
}

// Get 只读观察，权限丢失不会触发销毁。
func (s *Service) Get(ctx context.Context, groupID, userID string) (Access, error) {
	var access Access
	err := s.withGroup(ctx, groupID, func(ctx context.Context, session Session) error {
		if err := s.cfg.Authorization.RequireMember(ctx, groupID, userID); err != nil {
			return err
		}
		record, err := session.Load(ctx)
		if err != nil {
			return err
		}
		if record.State == Deleting || record.State == Destroyed {
			return ErrFenced
		}
		if err := s.fence(ctx, record); err != nil {
			return err
		}
		status := sandbox.Status{}
		if record.Handle.ID != "" {
			status, err = s.cfg.Provider.Get(ctx, record.Handle)
		}
		if err != nil {
			return err
		}
		access = s.access(record, status)
		return nil
	})
	return access, err
}

// TransferAdministrator 只更新群授权权威；资源 OwnerID、卷和环境身份保持稳定。
func (s *Service) TransferAdministrator(ctx context.Context, groupID, from, to string) error {
	return s.withGroup(ctx, groupID, func(ctx context.Context, session Session) error {
		record, err := session.Load(ctx)
		if err != nil {
			return err
		}
		if record.State == Deleting || record.State == Destroyed {
			return ErrFenced
		}
		return s.cfg.Authorization.TransferAdministrator(ctx, groupID, from, to)
	})
}
