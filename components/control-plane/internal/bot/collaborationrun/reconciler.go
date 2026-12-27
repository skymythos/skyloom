package collaborationrun

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ReconcilerConfig lists the reconciler's mandatory dependencies. The
// reconciler has no Start capability: it can only observe, cancel, settle
// real terminal evidence and recover leases.
type ReconcilerConfig struct {
	Repository        Repository
	Control           ExecutionControl
	Submitter         ContinuationSubmitter
	Checker           AuthorityChecker
	Publisher         EventPublisher // optional: nil leaves the outbox untouched
	Advancer          EnrollmentAdvancer
	Owner             string
	LeaseTTL          time.Duration
	PollInterval      time.Duration
	MaxPollInterval   time.Duration
	AuthorityInterval time.Duration
	BatchSize         int
}

type delegationTargetedObserver interface {
	NotifyDelegationObservation(ctx context.Context, rootID, id string) error
	ClaimDelegationsByID(ctx context.Context, owner string, ttl time.Duration, rootID string, ids []string) ([]Delegation, error)
}

func nextObserveDelay(polls int, base, maxDelay time.Duration) time.Duration {
	if maxDelay < base {
		maxDelay = base
	}
	delay := base
	switch {
	case polls >= 2:
		delay = base * 5
	case polls == 1:
		delay = base * 2
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

// EnrollmentAdvancer 继续原准备键上的 prepare 和 join。缺失时协调只刷新租约。
type EnrollmentAdvancer interface {
	AdvanceEnrollment(context.Context, Enrollment) error
}

type Reconciler struct {
	cfg ReconcilerConfig
}

func NewReconciler(cfg ReconcilerConfig) (*Reconciler, error) {
	if err := requireAll([]string{"repository", "execution control", "continuation submitter", "authority checker"},
		cfg.Repository, cfg.Control, cfg.Submitter, cfg.Checker); err != nil {
		return nil, err
	}
	if !validID(cfg.Owner) || cfg.LeaseTTL <= 0 || cfg.PollInterval <= 0 || cfg.AuthorityInterval <= 0 || cfg.BatchSize < 1 || cfg.BatchSize > 1000 {
		return nil, fmt.Errorf("%w: reconciler owner, leaseTTL, pollInterval, authorityInterval and batchSize are required", ErrInvalid)
	}
	if cfg.MaxPollInterval < cfg.PollInterval {
		cfg.MaxPollInterval = cfg.PollInterval
	}
	return &Reconciler{cfg: cfg}, nil
}

// Report counts what one RunOnce pass did. Errors are per-item and do not stop
// the pass; a dependency failure is reported, never turned into a state change.
type Report struct {
	ExpiredRoots           int
	RevokedRoots           int
	AuthorityErrors        int
	ClaimedDelegations     int
	Completed              int
	CancelRequested        int
	MarkedUnknown          int
	Abandoned              int
	ContinuationsSubmitted int
	ContinuationErrors     int
	EventsPublished        int
	OpenEnrollments        int
	Errors                 []error
}

func (r *Report) fail(err error) {
	if err != nil {
		r.Errors = append(r.Errors, err)
	}
}

func staleWrite(err error) bool {
	return errors.Is(err, ErrFenceMismatch) || errors.Is(err, ErrLeaseExpired)
}

// RunOnce executes one reconciliation pass. It is safe to run in several
// processes at once: every claim is fenced and SKIP LOCKED.
func (r *Reconciler) RunOnce(ctx context.Context) (Report, error) {
	var report Report
	repo := r.cfg.Repository
	due, err := repo.DueRoots(ctx, r.cfg.BatchSize)
	if err != nil {
		return report, err
	}
	for _, id := range due {
		if _, changed, stopErr := repo.RequestStop(ctx, id, StopExpire, "root deadline reached"); stopErr != nil {
			report.fail(stopErr)
		} else if changed {
			report.ExpiredRoots++
		}
	}
	r.sweepAuthority(ctx, &report)
	claimed, err := repo.ClaimDelegations(ctx, r.cfg.Owner, r.cfg.LeaseTTL, r.cfg.BatchSize)
	if err != nil {
		return report, err
	}
	for _, d := range claimed {
		report.ClaimedDelegations++
		r.reconcileDelegation(ctx, d, &report)
	}
	r.recoverContinuations(ctx, &report)
	r.recoverEnrollments(ctx, &report)
	r.publishEvents(ctx, &report)
	return report, nil
}

func (r *Reconciler) ObserveDelegations(ctx context.Context, rootID string, ids []string) Report {
	var report Report
	if len(ids) == 0 {
		return report
	}
	observer, ok := r.cfg.Repository.(delegationTargetedObserver)
	if !ok {
		return report
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if !validID(id) {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
		if err := observer.NotifyDelegationObservation(ctx, rootID, id); err != nil {
			report.fail(err)
		}
	}
	if len(unique) == 0 {
		return report
	}
	claimed, err := observer.ClaimDelegationsByID(ctx, r.cfg.Owner, r.cfg.LeaseTTL, rootID, unique)
	if err != nil {
		report.fail(err)
		return report
	}
	for _, d := range claimed {
		report.ClaimedDelegations++
		r.reconcileDelegation(ctx, d, &report)
	}
	return report
}

// sweepAuthority ends a root only on a positive revocation verdict with
// evidence. A checker error leaves the root untouched and is retried.
func (r *Reconciler) sweepAuthority(ctx context.Context, report *Report) {
	roots, err := r.cfg.Repository.RootsForAuthorityCheck(ctx, r.cfg.AuthorityInterval, r.cfg.BatchSize)
	if err != nil {
		report.fail(err)
		return
	}
	for _, root := range roots {
		verdict, err := r.cfg.Checker.CheckAuthority(ctx, root)
		switch {
		case err != nil:
			report.AuthorityErrors++
			report.fail(fmt.Errorf("%w: %w", ErrAuthorityDependency, err))
		case verdict.Valid:
			report.fail(r.cfg.Repository.TouchAuthority(ctx, root.ID))
		case verdict.Revoked && verdict.Evidence != "":
			if _, changed, stopErr := r.cfg.Repository.RequestStop(ctx, root.ID, StopRevoke, verdict.Evidence); stopErr != nil {
				report.fail(stopErr)
			} else if changed {
				report.RevokedRoots++
			}
		default:
			report.AuthorityErrors++
		}
	}
}

func (r *Reconciler) reconcileDelegation(ctx context.Context, d Delegation, report *Report) {
	repo := r.cfg.Repository
	control := r.cfg.Control
	caps := control.Capabilities()
	fence := d.Fence
	ref := ExecutionRef{InvocationID: d.ID, ExecutionID: d.ExecutionID, SessionID: d.TargetSessionID, AgentID: d.TargetAgentID, Target: d.Execution}
	handle := func(err error) bool {
		if err == nil {
			return true
		}
		if !staleWrite(err) {
			report.fail(err)
		}
		return false
	}
	poll := func(note string) {
		if scheduler, ok := repo.(delegationObservationScheduler); ok {
			delay := nextObserveDelay(d.ObservePolls+1, r.cfg.PollInterval, r.cfg.MaxPollInterval)
			handle(scheduler.ScheduleObservation(ctx, d.ID, fence, delay, false, note))
			return
		}
		handle(repo.Lease(ctx, d.ID, fence, r.cfg.PollInterval, note))
	}
	markUnknown := func(note string) {
		// A cancelling row stays cancelling (still holding its slot); every
		// other state moves to unknown, which also holds the slot.
		if d.State != DelegationUnknown && d.State != DelegationCancelling {
			if _, err := repo.MarkUnknown(ctx, d.ID, fence, note); !handle(err) {
				return
			}
			report.MarkedUnknown++
		}
		poll(note)
	}

	if d.State == DelegationAdmitted {
		// Never dispatched: BeginDispatch was not persisted, so Start cannot
		// have been sent. Safe to release.
		if _, err := repo.Abandon(ctx, d.ID, fence, "stale_admitted", false); handle(err) {
			report.Abandoned++
		}
		return
	}
	if !d.State.HoldsSlot() {
		return
	}
	if d.CancelRequestedAt != nil && d.State != DelegationCancelling && caps.CanCancel {
		if err := control.Cancel(ctx, ref); err != nil {
			poll("cancel_unavailable")
		} else if _, err := repo.MarkCancelling(ctx, d.ID, fence); handle(err) {
			report.CancelRequested++
			d.State = DelegationCancelling
		} else {
			return
		}
	}
	if !caps.CanLookup {
		markUnknown("execution control cannot verify the remote execution")
		return
	}
	observed, err := control.Lookup(ctx, ref)
	if err != nil {
		markUnknown("lookup_unavailable")
		return
	}
	switch observed.Phase {
	case PhaseTerminal:
		if observed.Terminal == nil || observed.Terminal.validate() != nil {
			markUnknown("terminal observation lacks valid evidence")
			return
		}
		evidence := *observed.Terminal
		if evidence.ExecutionID == "" {
			evidence.ExecutionID = observed.ExecutionID
		}
		if _, err := repo.Complete(ctx, d.ID, fence, evidence); handle(err) {
			report.Completed++
		}
	case PhaseRunning:
		if d.State == DelegationCancelling {
			poll("")
			return
		}
		if observed.ExecutionID == "" && d.ExecutionID == "" {
			markUnknown("running execution has no id")
			return
		}
		if _, err := repo.MarkAccepted(ctx, d.ID, fence, observed.ExecutionID); handle(err) {
			poll("")
		}
	case PhaseWaitingInput:
		if d.State == DelegationCancelling {
			poll("")
			return
		}
		if _, err := repo.SetWaitingInput(ctx, d.ID, fence, observed.ExecutionID); handle(err) {
			poll("")
		}
	case PhaseAbsent:
		if caps.AbsenceIsFinal && observed.Absence.covers(ref) && (d.State == DelegationDispatching || d.State == DelegationUnknown) {
			if _, err := repo.Abandon(ctx, d.ID, fence, "start_never_received", true); handle(err) {
				report.Abandoned++
			}
			return
		}
		markUnknown("remote execution is absent but absence is not proof")
	default:
		markUnknown("unknown execution phase")
	}
}

func (r *Reconciler) recoverEnrollments(ctx context.Context, report *Report) {
	open, err := r.cfg.Repository.ListOpenEnrollments(ctx, r.cfg.BatchSize)
	if err != nil {
		report.fail(err)
		return
	}
	report.OpenEnrollments = len(open)
	if r.cfg.Advancer != nil {
		for _, item := range open {
			if err = r.cfg.Advancer.AdvanceEnrollment(ctx, item); err != nil && !errors.Is(err, ErrRootNotActive) {
				report.fail(err)
			}
		}
		return
	}
	if _, err = r.cfg.Repository.NudgeOpenEnrollments(ctx, r.cfg.LeaseTTL, r.cfg.BatchSize); err != nil {
		report.fail(err)
	}
}

func (r *Reconciler) recoverContinuations(ctx context.Context, report *Report) {
	claims, err := r.cfg.Repository.ClaimContinuations(ctx, r.cfg.Owner, r.cfg.LeaseTTL, r.cfg.BatchSize)
	if err != nil {
		report.fail(err)
		return
	}
	for _, claim := range claims {
		permit, err := r.cfg.Repository.ContinuationPermit(ctx, claim.Continuation.ID, claim.Continuation.Fence)
		if err != nil {
			if !errors.Is(err, ErrRootNotActive) && !staleWrite(err) {
				report.fail(err)
			}
			continue
		}
		verdict, err := r.cfg.Checker.CheckAuthority(ctx, claim.Root)
		if err != nil || !verdict.Valid {
			report.ContinuationErrors++
			if err != nil {
				report.fail(ErrAuthorityDependency)
			}
			continue
		}
		// 授权读取可能阻塞，发送前再次读取许可。
		permit, err = r.cfg.Repository.ContinuationPermit(ctx, claim.Continuation.ID, claim.Continuation.Fence)
		if err != nil {
			continue
		}
		intent := ContinuationIntent{
			Permit: permit,
			ID:     claim.Continuation.ID, RootID: claim.Root.ID, OrganizationID: claim.Root.OrganizationID, WorkspaceID: claim.Root.WorkspaceID,
			ConversationID: claim.Root.ConversationID, OwnerUserID: claim.Root.OwnerUserID, DelegationIDs: claim.Continuation.DelegationIDs,
			IdempotencyKey: "collaboration-" + claim.Continuation.ID,
		}
		turnRef, err := r.cfg.Submitter.SubmitContinuation(ctx, intent)
		if err != nil {
			// Left submitting: the lease expires and the next pass retries the
			// same idempotency key (at-least-once).
			report.ContinuationErrors++
			report.fail(err)
			continue
		}
		if err := r.cfg.Repository.ConfirmContinuation(ctx, claim.Continuation.ID, claim.Continuation.Fence, turnRef); err != nil {
			if !staleWrite(err) {
				report.fail(err)
			}
			continue
		}
		report.ContinuationsSubmitted++
	}
}

func (r *Reconciler) publishEvents(ctx context.Context, report *Report) {
	if r.cfg.Publisher == nil {
		return
	}
	events, err := r.cfg.Repository.ClaimEvents(ctx, r.cfg.Owner, r.cfg.LeaseTTL, r.cfg.BatchSize)
	if err != nil {
		report.fail(err)
		return
	}
	for _, event := range events {
		if err := r.cfg.Publisher.Publish(ctx, event); err != nil {
			report.fail(err)
			continue
		}
		if err := r.cfg.Repository.MarkPublished(ctx, event.ID, event.Fence); err != nil && !staleWrite(err) {
			report.fail(err)
			continue
		}
		report.EventsPublished++
	}
}
