package group

import (
	"context"
	"errors"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// DestroyDissolved 只接受已确认的群解散。先提交永久 fence，再依次幂等清理运行实例、卷和群数据。
// 解散后仍保留 tombstone；相同 GroupChatID 不能重新分配到旧数据。
func (s *Service) DestroyDissolved(ctx context.Context, groupID string) error {
	if groupID == "" {
		return ErrInvalid
	}
	return s.withGroup(ctx, groupID, func(ctx context.Context, session Session) error {
		if err := s.cfg.Authorization.RequireDissolved(ctx, groupID); err != nil {
			return err
		}
		record, err := session.Load(ctx)
		if errors.Is(err, ErrNotFound) {
			record = s.newRecord(groupID)
		} else if err != nil {
			return err
		}
		if record.State == Destroyed {
			return nil
		}
		record.State = Deleting
		record.Leases = nil
		if err = session.Save(ctx, record); err != nil {
			return err
		}
		return s.destroy(ctx, session, &record)
	})
}

func (s *Service) observeDissolution(ctx context.Context, session Session, r *Record) error {
	if r.State == Deleting {
		return nil
	}
	// 只有明确解散证明会提交销毁意图；未获证明时保留当前状态，由后续协调继续观察。
	if s.cfg.Authorization.RequireDissolved(ctx, r.GroupChatID) == nil {
		r.State, r.Leases = Deleting, nil
		return session.Save(ctx, *r)
	}
	return nil
}

// Purge 是已确认解散后的显式清理入口。
func (s *Service) Purge(ctx context.Context, groupID string) error {
	return s.DestroyDissolved(ctx, groupID)
}

func (s *Service) destroy(ctx context.Context, session Session, r *Record) error {
	if err := s.fence(ctx, *r); err != nil {
		return err
	}
	if err := s.removeRuntime(ctx, session, r); err != nil {
		return err
	}
	if err := s.removeWorkspace(ctx, session, r); err != nil {
		return err
	}
	if !r.DataDeleted {
		if err := s.cfg.Cleanup.DeleteGroupData(ctx, r.GroupChatID); err != nil {
			return err
		}
		r.DataDeleted = true
		if err := session.Save(ctx, *r); err != nil {
			return err
		}
	}
	r.State = Destroyed
	return session.Save(ctx, *r)
}

func (s *Service) removeRuntime(ctx context.Context, session Session, r *Record) error {
	if r.RuntimeDeleted {
		return nil
	}
	if err := s.deleteRuntime(ctx, r); err != nil {
		return err
	}
	r.RuntimeDeleted = true
	return session.Save(ctx, *r)
}

func (s *Service) removeWorkspace(ctx context.Context, session Session, r *Record) error {
	if r.WorkspaceDeleted {
		return nil
	}
	if err := s.claimExistingWorkspace(ctx, r); err != nil {
		return err
	}
	if err := s.deleteWorkspace(ctx, r); err != nil {
		return err
	}
	r.WorkspaceDeleted = true
	return session.Save(ctx, *r)
}

func (s *Service) deleteRuntime(ctx context.Context, r *Record) error {
	if r.Handle.ID == "" {
		handles, err := s.cfg.Provider.List(ctx)
		if err != nil {
			return err
		}
		for _, handle := range handles {
			if handle.TaskID != r.EnvironmentID || handle.InstallationID != s.cfg.Runtime.InstallationID {
				continue
			}
			r.Handle = handle
			if err = s.fence(ctx, *r); err != nil {
				return err
			}
			if err = s.deleteHandle(ctx, handle); err != nil {
				return err
			}
		}
		return nil
	}
	return s.deleteHandle(ctx, r.Handle)
}

func (s *Service) deleteHandle(ctx context.Context, handle sandbox.Handle) error {
	if retirer, ok := s.cfg.Provider.(sandbox.CreationRuntimeRetirer); ok {
		retireCtx, cancel := context.WithTimeout(ctx, time.Minute)
		err := retirer.RetireRuntime(retireCtx, handle)
		cancel()
		if err != nil && !errors.Is(err, sandbox.ErrNotFound) {
			return err
		}
	}
	if err := s.cfg.Provider.Delete(ctx, handle); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		return err
	}
	// Delete 可能只提交删除意图；必须确认实例已消失，才允许删除持久卷。
	_, err := s.cfg.Provider.Get(ctx, handle)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrNotReady
}

func (s *Service) deleteWorkspace(ctx context.Context, r *Record) error {
	status, err := s.workspaces.GetPersistentWorkspace(ctx, r.Workspace.Reference)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.Workspace.Identity != "" && r.Workspace.Identity != status.Identity {
		return errors.New("group workspace identity changed before deletion")
	}
	if status.Identity == "" {
		return errors.New("group workspace identity missing before deletion")
	}
	if err = s.workspaces.DeletePersistentWorkspace(ctx, status.Reference, status.Identity); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		return err
	}
	_, err = s.workspaces.GetPersistentWorkspace(ctx, r.Workspace.Reference)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrNotReady
}
