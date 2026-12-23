package collaborationrun

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Repository is the persistence contract of the run primitives. PostgresRepository
// is the only production implementation; there is deliberately no in-memory one.
type Repository interface {
	Now(ctx context.Context) (time.Time, error)
	OpenRoot(ctx context.Context, in OpenRootInput) (Root, bool, error)
	GetRoot(ctx context.Context, id string) (Root, error)
	ListParticipants(ctx context.Context, rootID string) ([]Participant, error)
	GetDelegation(ctx context.Context, id string) (Delegation, error)
	Admit(ctx context.Context, in AdmitInput) (AdmitResult, error)
	BeginDispatch(ctx context.Context, id string, fence int64, leaseTTL time.Duration) (Delegation, error)
	Abandon(ctx context.Context, id string, fence int64, reason string, provenAbsent bool) (Delegation, error)
	MarkAccepted(ctx context.Context, id string, fence int64, executionID string) (Delegation, error)
	SetWaitingInput(ctx context.Context, id string, fence int64, executionID string) (Delegation, error)
	MarkUnknown(ctx context.Context, id string, fence int64, note string) (Delegation, error)
	MarkCancelling(ctx context.Context, id string, fence int64) (Delegation, error)
	Lease(ctx context.Context, id string, fence int64, ttl time.Duration, note string) error
	Complete(ctx context.Context, id string, fence int64, evidence TerminalEvidence) (CompleteResult, error)
	RequestStop(ctx context.Context, rootID string, kind StopKind, reason string) (Root, bool, error)
	FinishRoot(ctx context.Context, rootID string, outcome RootState) (Root, error)
	DueRoots(ctx context.Context, limit int) ([]string, error)
	RootsForAuthorityCheck(ctx context.Context, interval time.Duration, limit int) ([]Root, error)
	TouchAuthority(ctx context.Context, rootID string) error
	ClaimDelegations(ctx context.Context, owner string, ttl time.Duration, limit int) ([]Delegation, error)
	RegisterContinuation(ctx context.Context, in RegisterContinuationInput) (ContinuationTicket, error)
	ConfirmContinuation(ctx context.Context, id string, fence int64, turnRef string) error
	ClaimContinuations(ctx context.Context, owner string, ttl time.Duration, limit int) ([]ContinuationClaim, error)
	ContinuationPermit(ctx context.Context, id string, fence int64) (ContinuationPermit, error)
	ClaimEvents(ctx context.Context, owner string, ttl time.Duration, limit int) ([]Event, error)
	MarkPublished(ctx context.Context, id, fence int64) error
	BeginEnrollment(ctx context.Context, in EnrollmentInput) (Enrollment, error)
	PrepareEnrollment(ctx context.Context, in PrepareEnrollmentInput) (Enrollment, error)
	JoinEnrollment(ctx context.Context, in JoinEnrollmentInput) (Enrollment, error)
	NoteEnrollmentAdmitted(ctx context.Context, rootID, sessionID string) error
	ApplyWorkChange(ctx context.Context, in WorkChangeInput) (WorkChange, error)
	HandleWorkNotices(ctx context.Context, rootID string) error
	RecordReview(ctx context.Context, in ReviewInput) (ReviewReceipt, error)
	RecordDelivery(ctx context.Context, in DeliveryInput) (DeliveryJudgment, error)
	RetireMember(ctx context.Context, rootID, sessionID string, expectedSetRevision int64) (Participant, error)
	CompleteReplacement(ctx context.Context, in ReplacementInput) (Participant, error)
	SaveRoleProfile(ctx context.Context, in RoleUseProfile) (RoleUseProfile, error)
	ResolveRoleProfile(ctx context.Context, q ProfileQuery) (ProfileResolution, error)
	ResolveOwnerWork(ctx context.Context, q WorkRouteQuery) (Root, error)
	ClaimBusinessReceipt(ctx context.Context, in BusinessReceiptInput) (BusinessReceipt, bool, error)
	SaveParticipation(ctx context.Context, in ChannelParticipation) (ChannelParticipation, error)
	ResolveChannelWork(ctx context.Context, q ChannelRouteQuery) (Root, error)
	// GroupContext 只为已存在的群 Root 读取旧快照；新 Root 不再写入分享。
	GroupContext(ctx context.Context, groupRootID string) (text, digest string, err error)
	DeliveryArtifact(ctx context.Context, rootID string) (string, error)
	ListOpenEnrollments(ctx context.Context, limit int) ([]Enrollment, error)
	NudgeOpenEnrollments(ctx context.Context, minAge time.Duration, limit int) (int, error)
}

var _ Repository = (*PostgresRepository)(nil)

// Config 必须配置真实授权、目标和时钟；仅 hard 模式要求执行端预算证明。
type Config struct {
	BudgetMode  BudgetMode
	Repository  Repository
	Authority   RootAuthority
	Targets     TargetVerifier
	Enforcement EnforcementProver
	Checker     AuthorityChecker
	// ProofMaxAge bounds how old a RootProof may be. LeaseTTL is the lease
	// granted to a delegation caller. Owner names this process for leases.
	ProofMaxAge time.Duration
	LeaseTTL    time.Duration
	Owner       string
	// ManagedRoles 证明自动招募的发布身份是 Fusion 托管角色。为空时 EnsureMember 拒绝，避免外部 A2A 进入新路径。
	ManagedRoles ManagedRoleChecker
}

// Service is the admission entry point of the new automatic collaboration path.
// It is a separate path from Delegate/DispatchDirect: it does not wrap or
// replace them, so a missing policy here never disables existing A2A.
type Service struct {
	budgetMode  BudgetMode
	repo        Repository
	authority   RootAuthority
	targets     TargetVerifier
	enforcement EnforcementProver
	checker     AuthorityChecker
	managed     ManagedRoleChecker
	proofMaxAge time.Duration
	leaseTTL    time.Duration
	owner       string
}

func New(c Config) (*Service, error) {
	if err := requireAll([]string{"repository", "root authority", "target verifier", "authority checker"},
		c.Repository, c.Authority, c.Targets, c.Checker); err != nil {
		return nil, err
	}
	if c.BudgetMode != BudgetNone && isNil(c.Enforcement) {
		return nil, fmt.Errorf("%w: enforcement prover is required for hard budgets", ErrInvalid)
	}
	if c.BudgetMode != "" && c.BudgetMode != BudgetHard && c.BudgetMode != BudgetNone {
		return nil, ErrInvalid
	}
	if c.ProofMaxAge <= 0 || c.LeaseTTL <= 0 || !validID(c.Owner) {
		return nil, fmt.Errorf("%w: proofMaxAge, leaseTTL and owner are required", ErrInvalid)
	}
	return &Service{budgetMode: c.BudgetMode, repo: c.Repository, authority: c.Authority, targets: c.Targets, enforcement: c.Enforcement, checker: c.Checker,
		managed: c.ManagedRoles, proofMaxAge: c.ProofMaxAge, leaseTTL: c.LeaseTTL, owner: c.Owner}, nil
}

// ManagedRoleChecker 只回答发布身份是否为当前主体可读的 Fusion 托管角色。
// 读取失败必须返回 error；外部 A2A 返回 false 且无 error，不能被当成目录故障。
type ManagedRoleChecker interface {
	IsFusionManagedRole(ctx context.Context, principal identity.Principal, workspaceID, agentID, releaseID string) (bool, error)
}

type OpenRootRequest struct {
	Proof                RootProofRequest
	SessionIDs           []string
	ContractVersion      int
	CoordinatorSessionID string
}

// OpenRoot proves a current human root request, freezes the participant set and
// creates the root under the configured budget mode. A continuation, a tool
// call or an unproven message cannot become a root.
func (s *Service) OpenRoot(ctx context.Context, principal identity.Principal, request OpenRootRequest) (Root, error) {
	if principal.SubjectID == "" || !validID(request.Proof.WorkspaceID) || !validID(request.Proof.ConversationID) || !validID(request.Proof.TurnID) {
		return Root{}, ErrInvalid
	}
	contract := request.ContractVersion
	if contract == 0 {
		contract = ContractLegacy
	}
	if contract != ContractLegacy && contract != ContractFusionBot {
		return Root{}, ErrInvalid
	}
	minimum := 1
	if contract == ContractFusionBot {
		minimum = 0
		if !validID(request.CoordinatorSessionID) {
			return Root{}, fmt.Errorf("%w: fusion bot root requires the owner main session", ErrInvalid)
		}
	}
	if len(request.SessionIDs) < minimum || len(request.SessionIDs) > MaxParticipants {
		return Root{}, fmt.Errorf("%w: participants must be %d..%d", ErrInvalid, minimum, MaxParticipants)
	}
	seenSession := map[string]bool{}
	for _, id := range request.SessionIDs {
		if !validID(id) || seenSession[id] {
			return Root{}, fmt.Errorf("%w: participant session ids must be valid and unique", ErrInvalid)
		}
		seenSession[id] = true
	}
	proof, err := s.authority.ProveRoot(ctx, principal, request.Proof)
	if err != nil {
		return Root{}, classifyRootAuthority(err)
	}
	now, err := s.repo.Now(ctx)
	if err != nil {
		return Root{}, err
	}
	if err := proof.validate(principal, request.Proof, now, s.proofMaxAge); err != nil {
		return Root{}, err
	}
	if contract == ContractFusionBot {
		if proof.FusionBotID != FusionBotAgentID || proof.MainSessionID == "" {
			return Root{}, fmt.Errorf("%w: contract 2 requires the owner fusion bot", ErrRootAuthorityRejected)
		}
		if request.CoordinatorSessionID != proof.MainSessionID {
			return Root{}, fmt.Errorf("%w: coordinator session is not the attested fusion bot", ErrForbidden)
		}
		proof.CoordinatorID = proof.FusionBotID
	}
	scope := TargetScope{OrganizationID: proof.OrganizationID, WorkspaceID: proof.WorkspaceID, ConversationID: proof.ConversationID, OwnerUserID: proof.OwnerUserID, Audience: proof.Audience}
	audience := AudienceDigest(proof.Audience)
	participants := make([]Participant, 0, len(request.SessionIDs))
	seenAgent := map[string]bool{}
	for _, sessionID := range request.SessionIDs {
		facts, err := s.targets.CurrentTarget(ctx, principal, scope, sessionID)
		if err != nil {
			return Root{}, classifyTarget(err)
		}
		if err := facts.validate(); err != nil {
			return Root{}, ErrTargetMismatch
		}
		if facts.SessionID != sessionID || facts.OwnerUserID != proof.OwnerUserID || facts.OrganizationID != proof.OrganizationID ||
			facts.WorkspaceID != proof.WorkspaceID || facts.Project != proof.Project || facts.AudienceDigest != audience {
			return Root{}, ErrTargetMismatch
		}
		if facts.AgentID == proof.CoordinatorID {
			return Root{}, ErrSelfDelegation
		}
		if seenAgent[facts.AgentID] {
			return Root{}, fmt.Errorf("%w: duplicate participant agent", ErrInvalid)
		}
		seenAgent[facts.AgentID] = true
		participants = append(participants, facts)
	}
	root, _, err := s.repo.OpenRoot(ctx, OpenRootInput{Proof: proof, Participants: participants, BudgetMode: s.budgetMode, ContractVersion: contract, CoordinatorSessionID: request.CoordinatorSessionID})
	return root, err
}

func classifyRootAuthority(err error) error {
	for _, known := range []error{ErrRootAuthorityRejected, ErrRootFromContinuation, ErrGroupProofRequired, ErrRootAuthorityUnavailable, ErrForbidden} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("%w: %w", ErrRootAuthorityUnavailable, err)
}

func classifyTarget(err error) error {
	for _, known := range []error{ErrTargetMismatch, ErrTargetNotInRoot, ErrTargetUnavailable, ErrForbidden} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("%w: %w", ErrTargetUnavailable, err)
}

type AdmitRequest struct {
	SourceTurnID string
	RootID       string
	// DelegationID is the stable invocation ID, derived deterministically by
	// the caller so every retry of the same call maps to the same row.
	DelegationID    string
	CoordinatorID   string
	TargetSessionID string
	InputSHA256     string
	ReworkOf        string
}

type Admission struct {
	Delegation Delegation
	Replayed   bool
	// Limits are the only limits the execution may run under; they come from
	// the frozen root, never from model parameters.
	Limits ExecutionLimits
	Proof  EnforcementProof
}

func rootLimits(root Root) ExecutionLimits {
	return ExecutionLimits{DeadlineAt: root.DeadlineAt, MaxTokens: root.Limits.ReserveTokens, MaxCostMicros: root.Limits.ReserveCostMicros, Currency: root.Limits.Currency}
}

// Admit 核实主协调者、单层权限和原目标后原子接纳；hard 模式另外预占并证明硬预算，none 不建立共享预算。
func (s *Service) Admit(ctx context.Context, principal identity.Principal, request AdmitRequest) (Admission, error) {
	if principal.SubjectID == "" || !validID(request.RootID) || !validID(request.DelegationID) || !validID(request.CoordinatorID) ||
		(request.SourceTurnID != "" && !validID(request.SourceTurnID)) || !validID(request.TargetSessionID) || !sha256Pattern.MatchString(request.InputSHA256) || (request.ReworkOf != "" && !validID(request.ReworkOf)) {
		return Admission{}, ErrInvalid
	}
	root, err := s.repo.GetRoot(ctx, request.RootID)
	if err != nil {
		return Admission{}, err
	}
	if root.OwnerUserID != principal.SubjectID {
		return Admission{}, ErrForbidden
	}
	digest := digestOf("admit", request.RootID, request.CoordinatorID, request.DelegationID, request.TargetSessionID, request.InputSHA256, request.ReworkOf)
	if request.SourceTurnID != "" {
		digest = digestOf("admit-direct", digest, request.SourceTurnID)
	}
	if existing, err := s.repo.GetDelegation(ctx, request.DelegationID); err == nil {
		if existing.RootID != root.ID || existing.RequestDigest != digest {
			return Admission{}, ErrIdempotencyConflict
		}
		// A replay reads the stored fact; it never re-grants Start.
		if noteErr := s.repo.NoteEnrollmentAdmitted(ctx, root.ID, existing.TargetSessionID); noteErr != nil {
			return Admission{}, noteErr
		}
		return Admission{Delegation: existing, Replayed: true, Limits: rootLimits(root)}, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Admission{}, err
	}
	if root.State != RootActive {
		return Admission{}, ErrRootNotActive
	}
	participants, err := s.repo.ListParticipants(ctx, root.ID)
	if err != nil {
		return Admission{}, err
	}
	if request.CoordinatorID != root.CoordinatorID {
		for _, p := range participants {
			if p.AgentID == request.CoordinatorID {
				return Admission{}, ErrDepthExceeded
			}
		}
		return Admission{}, ErrNotCoordinator
	}
	var frozen *Participant
	for i := range participants {
		if participants[i].SessionID == request.TargetSessionID {
			frozen = &participants[i]
		}
	}
	if frozen == nil {
		return Admission{}, ErrTargetNotInRoot
	}
	if frozen.AgentID == root.CoordinatorID {
		return Admission{}, ErrSelfDelegation
	}
	verdict, err := s.checker.CheckAuthority(ctx, root)
	if err != nil {
		// A dependency failure never ends a root and never admits.
		return Admission{}, fmt.Errorf("%w: %w", ErrAuthorityDependency, err)
	}
	switch {
	case verdict.Valid:
	case verdict.Revoked && verdict.Evidence != "":
		if _, _, stopErr := s.repo.RequestStop(ctx, root.ID, StopRevoke, verdict.Evidence); stopErr != nil {
			return Admission{}, stopErr
		}
		return Admission{}, ErrRootNotActive
	default:
		return Admission{}, fmt.Errorf("%w: authority verdict is inconclusive", ErrAuthorityDependency)
	}
	scope := TargetScope{OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, OwnerUserID: root.OwnerUserID, Audience: root.Audience}
	live, err := s.targets.CurrentTarget(ctx, principal, scope, request.TargetSessionID)
	if err != nil {
		return Admission{}, classifyTarget(err)
	}
	if !frozen.AcceptsNewDelegation() {
		return Admission{}, ErrMembershipNotActive
	}
	if err := live.validate(); err != nil || !live.SameTarget(*frozen) {
		return Admission{}, ErrTargetMismatch
	}
	limits := rootLimits(root)
	var proof EnforcementProof
	if root.Limits.BudgetMode != BudgetNone {
		if isNil(s.enforcement) {
			return Admission{}, ErrEnforcementUnavailable
		}
		proof, err = s.enforcement.ProveEnforcement(ctx, live, limits)
		if err != nil {
			if errors.Is(err, ErrEnforcementUnavailable) {
				return Admission{}, err
			}
			return Admission{}, fmt.Errorf("%w: %w", ErrEnforcementUnavailable, err)
		}
		now, err := s.repo.Now(ctx)
		if err != nil {
			return Admission{}, err
		}
		if err := proof.covers(live.Execution, limits, now); err != nil {
			return Admission{}, err
		}
	}
	result, err := s.repo.Admit(ctx, AdmitInput{
		RootID: root.ID, DelegationID: request.DelegationID, CoordinatorID: request.CoordinatorID, TargetSessionID: request.TargetSessionID,
		SourceTurnID: request.SourceTurnID, InputSHA256: request.InputSHA256, RequestDigest: digest, ReworkOf: request.ReworkOf, Live: live,
		EnforcementExpiresAt: proof.ExpiresAt, Enforcement: proof, LeaseOwner: s.owner, LeaseTTL: s.leaseTTL,
	})
	if err != nil {
		return Admission{}, err
	}
	if noteErr := s.repo.NoteEnrollmentAdmitted(ctx, root.ID, request.TargetSessionID); noteErr != nil {
		return Admission{}, noteErr
	}
	return Admission{Delegation: result.Delegation, Replayed: result.Replayed, Limits: limits, Proof: proof}, nil
}

// BeginDispatch grants permission to send Start exactly once (see the
// repository for the replay rule).
func (s *Service) BeginDispatch(ctx context.Context, id string, fence int64) (Delegation, error) {
	d, err := s.repo.GetDelegation(ctx, id)
	if err != nil {
		return Delegation{}, err
	}
	if d.State != DelegationAdmitted {
		return s.repo.BeginDispatch(ctx, id, fence, s.leaseTTL)
	}
	root, err := s.repo.GetRoot(ctx, d.RootID)
	if err != nil {
		return Delegation{}, err
	}
	verdict, err := s.checker.CheckAuthority(ctx, root)
	if err != nil || (!verdict.Valid && !verdict.Revoked) {
		return Delegation{}, ErrAuthorityDependency
	}
	if !verdict.Valid {
		if _, _, err = s.repo.RequestStop(ctx, root.ID, StopRevoke, "authority_revoked"); err != nil {
			return Delegation{}, err
		}
		return Delegation{}, ErrRootNotActive
	}
	participants, err := s.repo.ListParticipants(ctx, root.ID)
	if err != nil {
		return Delegation{}, err
	}
	live, err := s.targets.CurrentTarget(ctx, identity.Principal{SubjectID: root.OwnerUserID}, TargetScope{OrganizationID: root.OrganizationID, WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, OwnerUserID: root.OwnerUserID, Audience: root.Audience}, d.TargetSessionID)
	if err != nil {
		return Delegation{}, classifyTarget(err)
	}
	matched := false
	for _, pinned := range participants {
		if pinned.SessionID == d.TargetSessionID && pinned.SameTarget(live) {
			matched = true
		}
	}
	if !matched {
		return Delegation{}, ErrTargetMismatch
	}
	return s.repo.BeginDispatch(ctx, id, fence, s.leaseTTL)
}

func (s *Service) MarkAccepted(ctx context.Context, id string, fence int64, executionID string) (Delegation, error) {
	if !validID(executionID) {
		return Delegation{}, ErrInvalid
	}
	return s.repo.MarkAccepted(ctx, id, fence, executionID)
}

func (s *Service) SetWaitingInput(ctx context.Context, id string, fence int64, executionID string) (Delegation, error) {
	return s.repo.SetWaitingInput(ctx, id, fence, executionID)
}

func (s *Service) ExtendLease(ctx context.Context, id string, fence int64) error {
	return s.repo.Lease(ctx, id, fence, s.leaseTTL, "")
}

// Complete records real terminal evidence. Time and cancel acceptance never
// produce a terminal state; only evidence does.
func (s *Service) Complete(ctx context.Context, id string, fence int64, evidence TerminalEvidence) (CompleteResult, error) {
	return s.repo.Complete(ctx, id, fence, evidence)
}

// CancelRoot lets the owner or a workspace manager stop a root.
func (s *Service) CancelRoot(ctx context.Context, principal identity.Principal, rootID, reason string) (Root, error) {
	root, err := s.ownedRoot(ctx, principal, rootID, true)
	if err != nil {
		return Root{}, err
	}
	stopped, _, err := s.repo.RequestStop(ctx, root.ID, StopCancel, reason)
	return stopped, err
}

func (s *Service) FinishRoot(ctx context.Context, principal identity.Principal, rootID string, outcome RootState) (Root, error) {
	root, err := s.ownedRoot(ctx, principal, rootID, false)
	if err != nil {
		return Root{}, err
	}
	return s.repo.FinishRoot(ctx, root.ID, outcome)
}

func (s *Service) ownedRoot(ctx context.Context, principal identity.Principal, rootID string, allowManager bool) (Root, error) {
	if principal.SubjectID == "" || !validID(rootID) {
		return Root{}, ErrForbidden
	}
	root, err := s.repo.GetRoot(ctx, rootID)
	if err != nil {
		return Root{}, err
	}
	if root.OwnerUserID != principal.SubjectID && !(allowManager && principal.CanManageWorkspace(root.WorkspaceID)) {
		return Root{}, ErrForbidden
	}
	return root, nil
}

// RegisterContinuation is phase one of the continuation protocol; the caller
// must then submit with the returned ticket and call ConfirmContinuation.
func (s *Service) RegisterContinuation(ctx context.Context, principal identity.Principal, rootID, batchID string, delegationIDs []string) (ContinuationTicket, error) {
	if !validID(batchID) || len(delegationIDs) == 0 || len(delegationIDs) > MaxParticipants*8 {
		return ContinuationTicket{}, ErrInvalid
	}
	root, err := s.ownedRoot(ctx, principal, rootID, false)
	if err != nil {
		return ContinuationTicket{}, err
	}
	return s.repo.RegisterContinuation(ctx, RegisterContinuationInput{ID: batchID, RootID: root.ID, DelegationIDs: delegationIDs, Owner: s.owner, LeaseTTL: s.leaseTTL})
}

func (s *Service) ConfirmContinuation(ctx context.Context, id string, fence int64, turnRef string) error {
	return s.repo.ConfirmContinuation(ctx, id, fence, turnRef)
}
