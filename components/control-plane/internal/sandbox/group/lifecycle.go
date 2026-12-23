package group

import (
	"context"
	"errors"
)

// Renew 只能续订调用者仍有效的租约；过期租约须重新 Acquire。
func (s *Service) Renew(ctx context.Context, groupID, userID, leaseID string) (Access, error) {
	var access Access
	err := s.withGroup(ctx, groupID, func(ctx context.Context, session Session) error {
		if err := s.cfg.Authorization.RequireMember(ctx, groupID, userID); err != nil {
			return err
		}
		record, err := session.Load(ctx)
		if err != nil {
			return err
		}
		lease, err := s.renewableLease(record, userID, leaseID)
		if err != nil {
			return err
		}
		if err := s.fence(ctx, record); err != nil {
			return err
		}
		status, err := s.cfg.Provider.Get(ctx, record.Handle)
		if err != nil {
			return err
		}
		if !ready(status) {
			return ErrNotReady
		}
		record.LastActivityAt = s.cfg.Now()
		lease.ExpiresAt = record.LastActivityAt.Add(s.cfg.LeaseTTL)
		record.Leases[leaseID] = lease
		if err = session.Save(ctx, record); err != nil {
			return err
		}
		access = s.access(record, status)
		access.LeaseID, access.LeaseExpiresAt = leaseID, lease.ExpiresAt
		return nil
	})
	return access, err
}

func (s *Service) renewableLease(record Record, userID, leaseID string) (Lease, error) {
	if record.State == Deleting || record.State == Destroyed {
		return Lease{}, ErrFenced
	}
	lease, ok := record.Leases[leaseID]
	if !ok || lease.UserID != userID || !lease.ExpiresAt.After(s.cfg.Now()) {
		return Lease{}, ErrNotFound
	}
	return lease, nil
}

// Release 幂等释放不透明租约；即使调用者已失去群权限也能释放资源保护。
func (s *Service) Release(ctx context.Context, groupID, leaseID string) error {
	return s.withGroup(ctx, groupID, func(ctx context.Context, session Session) error {
		record, err := session.Load(ctx)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, ok := record.Leases[leaseID]; !ok {
			return nil
		}
		delete(record.Leases, leaseID)
		record.LastActivityAt = s.cfg.Now()
		return session.Save(ctx, record)
	})
}

func (s *Service) busy(ctx context.Context, r *Record) (bool, error) {
	for id, lease := range r.Leases {
		if lease.ExpiresAt.After(s.cfg.Now()) {
			return true, nil
		}
		delete(r.Leases, id)
	}
	return s.cfg.Activity.ActiveExecutions(ctx, r.GroupChatID, r.EnvironmentID)
}

// Stop 只允许群管理员，并拒绝仍有执行或有效租约的实例；卷始终保留。
func (s *Service) Stop(ctx context.Context, groupID, userID string) error {
	return s.withGroup(ctx, groupID, func(ctx context.Context, session Session) error {
		if err := s.cfg.Authorization.RequireAdministrator(ctx, groupID, userID); err != nil {
			return err
		}
		record, err := session.Load(ctx)
		if err != nil {
			return err
		}
		if record.State == Deleting || record.State == Destroyed {
			return ErrFenced
		}
		return s.stop(ctx, session, &record)
	})
}

func (s *Service) stop(ctx context.Context, session Session, r *Record) error {
	if r.State == Sleeping {
		return nil
	}
	active, err := s.busy(ctx, r)
	if err != nil {
		return err
	}
	if active {
		return ErrBusy
	}
	if r.Handle.ID == "" {
		return ErrNotReady
	}
	r.State = Stopping
	if err = session.Save(ctx, *r); err != nil {
		return err
	}
	return s.finishStop(ctx, session, r)
}

func (s *Service) finishStop(ctx context.Context, session Session, r *Record) error {
	if err := s.fence(ctx, *r); err != nil {
		return err
	}
	if err := s.hibernateOrStop(ctx, r); err != nil {
		return err
	}
	r.State = Sleeping
	return session.Save(ctx, *r)
}

// Reconcile 由宿主监督器调用；清理已持久 fence 的任务，并恢复中断操作和闲时休眠。
func (s *Service) Reconcile(ctx context.Context) error {
	ids, err := s.cfg.Repository.List(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		err = s.withGroup(ctx, id, func(ctx context.Context, session Session) error {
			r, loadErr := session.Load(ctx)
			if loadErr != nil {
				return loadErr
			}
			return s.reconcileRecord(ctx, session, &r)
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Service) reconcileRecord(ctx context.Context, session Session, r *Record) error {
	if r.State == Destroyed {
		return nil
	}
	if err := s.observeDissolution(ctx, session, r); err != nil {
		return err
	}
	if r.State == Deleting {
		return s.destroy(ctx, session, r)
	}
	if r.State == Stopping {
		return s.finishStop(ctx, session, r)
	}
	if r.State == Starting {
		_, err := s.ensureRunning(ctx, session, r)
		return err
	}
	if r.State == Provisioning {
		_, err := s.provision(ctx, session, r)
		return err
	}
	if r.State == Running && !s.cfg.Now().Before(r.LastActivityAt.Add(s.cfg.IdleTimeout)) {
		err := s.stop(ctx, session, r)
		if errors.Is(err, ErrBusy) {
			return nil
		}
		return err
	}
	return nil
}
