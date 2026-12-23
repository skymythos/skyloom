package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

// WaitingExpiryStore transitions waiting runs past wait_expires_at to failed/wait_expired.
type WaitingExpiryStore interface {
	ExpireWaitingRuns(ctx context.Context, now time.Time, limit int) ([]automation.Run, error)
}

// ExternalWaitCanceler propagates parent run cancellation or wait expiry to external domains
// (such as delegated employee invocations or child workflow tasks).
type ExternalWaitCanceler interface {
	CancelExternalWait(ctx context.Context, workspaceID, runID string, wait automation.ExternalWait) error
}

// applySuspensionState maintains wall-clock pause boundaries and monotonic WaitRevision on Run.
func applySuspensionState(run *automation.Run, policy *automation.Policy, now time.Time) {
	if run == nil {
		return
	}
	if run.Status != automation.StatusWaiting || !automation.HasExternalWait(*run) {
		run.SuspendedAt = nil
		run.WaitExpiresAt = nil
		return
	}
	utc := now.UTC()
	if run.SuspendedAt == nil {
		run.SuspendedAt = &utc
		run.WaitRevision++
	} else if run.WaitRevision == 0 {
		run.WaitRevision = 1
	}
	if run.WaitExpiresAt == nil {
		exp := earliestWaitExpiry(*run, run.SuspendedAt.Add(automation.EffectiveWaitTTL(policy)))
		run.WaitExpiresAt = &exp
	}
	stampNodeWaitMetadata(run)
}

func stampNodeWaitMetadata(run *automation.Run) {
	for i := range run.Nodes {
		if run.Nodes[i].Status != automation.StatusWaiting || run.Nodes[i].Wait == nil {
			continue
		}
		if run.Nodes[i].Wait.WaitRevision == 0 {
			run.Nodes[i].Wait.WaitRevision = run.WaitRevision
		}
		if run.Nodes[i].Wait.ExpiresAt.IsZero() && run.WaitExpiresAt != nil {
			run.Nodes[i].Wait.ExpiresAt = *run.WaitExpiresAt
		}
	}
}

func earliestWaitExpiry(run automation.Run, fallback time.Time) time.Time {
	best := fallback
	for _, n := range run.Nodes {
		if n.Status == automation.StatusWaiting && n.Wait != nil && !n.Wait.ExpiresAt.IsZero() && n.Wait.ExpiresAt.Before(best) {
			best = n.Wait.ExpiresAt
		}
	}
	return best
}

func (s *Service) policyForRun(ctx context.Context, run automation.Run) *automation.Policy {
	if s.Store == nil || strings.TrimSpace(run.DefinitionID) == "" || run.Revision == 0 {
		return nil
	}
	rev, err := s.Store.GetRevision(ctx, run.WorkspaceID, run.DefinitionID, run.Revision)
	if err != nil {
		return nil
	}
	return rev.Definition.Policy
}

// ResolveExternalWait durably records an idempotent, wait_revision-fenced external wait
// outcome and resumes execution across fresh sandbox provisioning with real-time principal recheck.
func (s *Service) ResolveExternalWait(
	ctx context.Context,
	p iam.Principal,
	workspace, id, commandKey string,
	expectedGeneration, expectedWaitRevision uint64,
	resolutions ...automation.ExternalWaitResolution,
) (RecoveryOperation, error) {
	if !allowed(p, workspace, true) {
		return RecoveryOperation{}, ErrForbidden
	}
	if !validExternalWaitResolveInput(commandKey, expectedGeneration, resolutions) {
		return RecoveryOperation{}, ErrInvalid
	}
	if s.Recoveries == nil || s.Workers == nil || s.Store == nil {
		return RecoveryOperation{}, ErrUnavailable
	}
	run, err := s.Store.GetRun(ctx, workspace, id)
	if err != nil {
		return RecoveryOperation{}, err
	}
	if p.SubjectID != run.CreatedBy && !p.CanManageWorkspace(workspace) {
		return RecoveryOperation{}, ErrForbidden
	}
	payload, _ := json.Marshal(recoveryPayload{
		Generation:      expectedGeneration,
		WaitRevision:    expectedWaitRevision,
		WaitResolutions: resolutions,
	})
	command := recovery.Command{
		Key:                recovery.Key{WorkspaceID: workspace, Kind: agentsRecoveryKind, RunID: id, CommandID: commandKey},
		ActorID:            p.SubjectID,
		ExpectedGeneration: expectedGeneration,
		Payload:            payload,
	}
	if err := s.validateExternalWaitCommand(ctx, command, run, expectedGeneration, expectedWaitRevision); err != nil {
		return RecoveryOperation{}, err
	}
	return s.dispatchRecoveryCommand(ctx, command)
}

func validExternalWaitResolveInput(commandKey string, expectedGeneration uint64, resolutions []automation.ExternalWaitResolution) bool {
	if strings.TrimSpace(commandKey) == "" || len(commandKey) > 200 || expectedGeneration == 0 || len(resolutions) == 0 {
		return false
	}
	for _, res := range resolutions {
		if strings.TrimSpace(res.NodeID) == "" || strings.TrimSpace(res.WaitID) == "" {
			return false
		}
	}
	return true
}

func (s *Service) validateExternalWaitCommand(
	ctx context.Context,
	command recovery.Command,
	run automation.Run,
	expectedGeneration, expectedWaitRevision uint64,
) error {
	prior, readErr := s.Recoveries.Get(ctx, command.Key)
	if readErr != nil && !errors.Is(readErr, recovery.ErrNotFound) {
		return readErr
	}
	if errors.Is(readErr, recovery.ErrNotFound) {
		if runGeneration(run) != expectedGeneration || run.Status != automation.StatusWaiting {
			return ErrConflict
		}
		if expectedWaitRevision > 0 && run.WaitRevision != expectedWaitRevision {
			return ErrConflict
		}
		return nil
	}
	if prior.Fingerprint != recovery.Fingerprint(command.ActorID, command.Payload) {
		return ErrConflict
	}
	return nil
}

func (s *Service) dispatchRecoveryCommand(ctx context.Context, command recovery.Command) (RecoveryOperation, error) {
	accepted, err := s.Recoveries.Accept(ctx, command)
	if errors.Is(err, recovery.ErrConflict) {
		return RecoveryOperation{}, ErrConflict
	}
	if err != nil {
		return RecoveryOperation{}, err
	}
	result, err := recovery.Execute(ctx, s.Recoveries, accepted.Key, s.applyRecovery)
	if result.CommandID != "" {
		accepted = result
	}
	if errors.Is(err, recovery.ErrRejected) {
		return recoveryOperation(accepted), recoveryFailure(accepted.Failure)
	}
	return recoveryOperation(accepted), nil
}

func (s *Service) cancelExternalWaitsBestEffort(ctx context.Context, run automation.Run) {
	if s.WaitCanceler == nil {
		return
	}
	for _, node := range run.Nodes {
		if node.Wait == nil {
			continue
		}
		if node.Wait.Kind != automation.WaitEmployeeInvocation && node.Wait.Kind != automation.WaitWorkflowTask {
			continue
		}
		_ = s.WaitCanceler.CancelExternalWait(ctx, run.WorkspaceID, run.ID, *node.Wait)
	}
}

func (s *Service) reconcileExpiredWaits(ctx context.Context) bool {
	expiryStore, ok := s.Store.(WaitingExpiryStore)
	if !ok {
		return false
	}
	expired, err := expiryStore.ExpireWaitingRuns(ctx, time.Now().UTC(), 50)
	if err != nil || len(expired) == 0 {
		return false
	}
	for _, run := range expired {
		s.cancelExternalWaitsBestEffort(ctx, run)
		if s.Workers != nil {
			_, _ = s.Workers.Cancel(ctx, run.WorkspaceID, run.ID)
		}
	}
	return true
}

func (s *Service) expiryWorker(ctx context.Context) {
	if _, ok := s.Store.(WaitingExpiryStore); !ok {
		return
	}
	backoff := pollbackoff.NewIdle(time.Second)
	for {
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
		if s.reconcileExpiredWaits(ctx) {
			backoff.Reset()
		}
	}
}
