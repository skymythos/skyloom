package group

import (
	"context"
	"errors"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

func (s *Service) memberEnvironment(ctx context.Context, session Session, groupID, userID string) (Record, error) {
	if err := s.cfg.Authorization.RequireMember(ctx, groupID, userID); err != nil {
		return Record{}, err
	}
	record, err := session.Load(ctx)
	if errors.Is(err, ErrNotFound) {
		record = s.newRecord(groupID)
		err = session.Save(ctx, record)
	}
	if err != nil {
		return Record{}, err
	}
	if record.State == Deleting || record.State == Destroyed {
		return Record{}, ErrFenced
	}
	return record, nil
}

func (s *Service) ensureVolume(ctx context.Context, session Session, r *Record) error {
	if r.Workspace.Identity != "" {
		return nil
	}
	status, err := s.workspaces.EnsurePersistentWorkspace(ctx, r.Workspace)
	if err != nil {
		return err
	}
	if status.Reference == "" || status.Identity == "" {
		return errors.New("provider returned workspace without identity")
	}
	r.Workspace.Reference, r.Workspace.Identity = status.Reference, status.Identity
	if status.Bootstrap != nil {
		r.Workspace.BootstrapNonce = status.Bootstrap.Nonce
	}
	r.Spec = s.spec(*r)
	if err = r.Spec.Validate(); err != nil {
		return err
	}
	return session.Save(ctx, *r)
}

func (s *Service) ensureHandle(ctx context.Context, session Session, r *Record) error {
	if r.Handle.ID != "" {
		return nil
	}
	if err := s.claimWorkspace(ctx, *r); err != nil {
		return err
	}
	spec := r.Spec
	if tok := s.daemonToken(*r); tok != "" && s.cfg.SecretLeases != nil {
		lease, leaseErr := s.cfg.SecretLeases.Issue(ctx, "runner:"+r.EnvironmentID+":daemon-auth", 2*time.Hour, true, sandbox.SecretMaterial{sandboxtoken.DaemonTokenEnv: []byte(tok)})
		if leaseErr != nil {
			return leaseErr
		}
		spec.RequiredFeatures = append(append([]sandbox.Feature(nil), spec.RequiredFeatures...), sandbox.FeatureSecretLease)
		spec.Bootstrap.SecretLeases = append(append([]sandbox.SecretLeaseRef(nil), spec.Bootstrap.SecretLeases...), lease)
	}
	handle, err := s.cfg.Provider.Create(ctx, spec)
	if err != nil {
		return err
	}
	if handle.ID == "" {
		return errors.New("provider returned empty group handle")
	}
	r.Handle = handle
	return session.Save(ctx, *r)
}
