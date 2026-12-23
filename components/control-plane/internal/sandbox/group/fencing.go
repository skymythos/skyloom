package group

import (
	"context"
	"errors"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (s *Service) withGroup(ctx context.Context, id string, fn func(context.Context, Session) error) error {
	return s.cfg.Repository.WithGroup(ctx, id, func(session Session) error {
		operation := session.LifecycleContext(ctx)
		if err := sandbox.CheckLifecycleOperation(operation); err != nil {
			return err
		}
		return fn(operation, session)
	})
}

func (s *Service) fence(ctx context.Context, r Record) error {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return err
	}
	if r.Handle.ID == "" {
		return nil
	}
	if fencer, ok := s.cfg.Provider.(sandbox.LifecycleFencer); ok {
		return fencer.FenceLifecycleOperation(ctx, r.Handle, r.Workspace.Reference, r.Workspace.Identity)
	}
	return nil
}

// claimWorkspace 仅认领已存在且身份匹配的卷；带 Identity 的 Ensure 禁止重建丢失的卷。
func (s *Service) claimWorkspace(ctx context.Context, r Record) error {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return err
	}
	_, err := s.workspaces.EnsurePersistentWorkspace(ctx, r.Workspace)
	return err
}

func (s *postgresSession) LifecycleContext(ctx context.Context) context.Context {
	return sandbox.WithLifecycleOperation(ctx, s.version, func(check context.Context) error {
		if !s.active.Load() {
			return sandbox.ErrLifecycleSuperseded
		}
		var version uint64
		err := s.conn.QueryRow(check, "SELECT version FROM group_sandbox_operations WHERE group_chat_id=$1", s.id).Scan(&version)
		if err != nil {
			return err
		}
		if version != s.version {
			return sandbox.ErrLifecycleSuperseded
		}
		return nil
	})
}

func (s *postgresSession) nextVersion(ctx context.Context) error {
	return s.conn.QueryRow(ctx, `INSERT INTO group_sandbox_operations(group_chat_id,version) VALUES($1,1)
 ON CONFLICT(group_chat_id) DO UPDATE SET version=group_sandbox_operations.version+1 RETURNING version`, s.id).Scan(&s.version)
}

func (s *Service) claimExistingWorkspace(ctx context.Context, r *Record) error {
	status, err := s.workspaces.GetPersistentWorkspace(ctx, r.Workspace.Reference)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.Workspace.Identity != "" && r.Workspace.Identity != status.Identity {
		return errors.New("group workspace identity changed before claim")
	}
	if status.Identity == "" {
		return errors.New("group workspace has no identity")
	}
	r.Workspace.Identity = status.Identity
	return s.claimWorkspace(ctx, *r)
}
