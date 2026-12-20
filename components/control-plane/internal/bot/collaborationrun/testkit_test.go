package collaborationrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Everything in this file is test fixture code. None of it is a production
// adapter: the fakes below stand in for the real IAM/chat/release/machine and
// execution authorities that E2 has to provide.

type offsetClock struct{ offset atomic.Int64 }

func (c *offsetClock) Now(ctx context.Context, db RowQuerier) (time.Time, error) {
	now, err := databaseClock{}.Now(ctx, db)
	if err != nil {
		return time.Time{}, err
	}
	return now.Add(time.Duration(c.offset.Load())), nil
}

func (c *offsetClock) Advance(d time.Duration) { c.offset.Add(int64(d)) }

func testLimits() Limits {
	return Limits{
		BudgetMode:     BudgetHard,
		MaxConcurrency: 3, MaxTotalDelegations: 6, MaxDepth: 1, MaxReworkPerTask: 1, MaxContinuations: 3,
		MaxTotalTokens: 6000, MaxTotalCostMicros: 6000, Currency: "USD", RootTTL: 10 * time.Minute,
		ReserveTokens: 1000, ReserveCostMicros: 1000,
		WindowMaxRoots: 5, WindowMaxDelegations: 12, WindowMaxTokens: 12000, WindowMaxCostMicros: 12000,
	}
}

type fakeAuthority struct {
	h          *harness
	mutate     func(*RootProof)
	err        error
	fusionMain bool
}

func (f *fakeAuthority) ProveRoot(_ context.Context, principal identity.Principal, request RootProofRequest) (RootProof, error) {
	if f.err != nil {
		return RootProof{}, f.err
	}
	now, _ := f.h.repo.Now(context.Background())
	key := fmt.Sprintf("web_turn:%s:%s:%s", request.WorkspaceID, request.ConversationID, request.TurnID)
	proof := RootProof{
		Source: request.Source, HumanRequest: true, RootRequestKey: key, OwnerUserID: principal.SubjectID, OrganizationID: "org-1",
		WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, TurnID: request.TurnID, MessageID: "msg-" + request.TurnID,
		CoordinatorID: "coord-agent", Project: ProjectRef{Authority: ProjectConversationWorkspace, ID: request.ConversationID},
		Audience: Audience{Kind: AudienceDirect, ID: principal.SubjectID}, ObservedAt: now,
	}
	proof.ProofDigest = digestOf("proof", key, principal.SubjectID, proof.MessageID)
	if f.fusionMain {
		proof.FusionBotID = FusionBotAgentID
		proof.MainSessionID = request.ConversationID
	}
	if f.mutate != nil {
		f.mutate(&proof)
	}
	return proof, nil
}

type fakeTargets struct {
	mu    sync.Mutex
	facts map[string]Participant
	err   error
}

func (f *fakeTargets) CurrentTarget(_ context.Context, _ identity.Principal, _ TargetScope, sessionID string) (Participant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return Participant{}, f.err
	}
	p, ok := f.facts[sessionID]
	if !ok {
		return Participant{}, ErrTargetMismatch
	}
	return p, nil
}

func (f *fakeTargets) edit(sessionID string, fn func(*Participant)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.facts[sessionID]
	fn(&p)
	f.facts[sessionID] = p
}

type fakeEnforcement struct {
	h        *harness
	err      error
	override func(*EnforcementProof)
	calls    atomic.Int64
}

func (f *fakeEnforcement) ProveEnforcement(_ context.Context, target Participant, limits ExecutionLimits) (EnforcementProof, error) {
	f.calls.Add(1)
	if f.err != nil {
		return EnforcementProof{}, f.err
	}
	now, _ := f.h.repo.Now(context.Background())
	proof := EnforcementProof{
		Contract: "test-fixture-contract", Target: target.Execution, DeadlineEnforced: true, TokenCapEnforced: true, CostCapEnforced: true,
		MaxTokens: limits.MaxTokens, MaxCostMicros: limits.MaxCostMicros, Currency: limits.Currency, ExpiresAt: now.Add(time.Hour),
	}
	if f.override != nil {
		f.override(&proof)
	}
	return proof, nil
}

type fakeChecker struct {
	mu      sync.Mutex
	verdict AuthorityVerdict
	err     error
}

func (f *fakeChecker) CheckAuthority(context.Context, Root) (AuthorityVerdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.verdict, f.err
}

func (f *fakeChecker) set(v AuthorityVerdict, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verdict, f.err = v, err
}

type allowAuthorizer struct {
	writeErr error
	readErr  error
}

func (a allowAuthorizer) AuthorizePolicyWrite(context.Context, identity.Principal, string, string) error {
	return a.writeErr
}

func (a allowAuthorizer) AuthorizePolicyRead(context.Context, identity.Principal, string, string) error {
	return a.readErr
}

type fakeControl struct {
	mu       sync.Mutex
	caps     ExecutionCapabilities
	observe  func(ExecutionRef) (ExecutionObservation, error)
	cancelFn func(ExecutionRef) error
	cancels  []ExecutionRef
	lookups  []ExecutionRef
}

func (f *fakeControl) Capabilities() ExecutionCapabilities {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.caps
}

func (f *fakeControl) Lookup(_ context.Context, ref ExecutionRef) (ExecutionObservation, error) {
	f.mu.Lock()
	f.lookups = append(f.lookups, ref)
	observe := f.observe
	f.mu.Unlock()
	if observe == nil {
		return ExecutionObservation{}, ErrExecutionUnverifiable
	}
	return observe(ref)
}

func (f *fakeControl) Cancel(_ context.Context, ref ExecutionRef) error {
	f.mu.Lock()
	f.cancels = append(f.cancels, ref)
	fn := f.cancelFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ref)
	}
	return nil
}

func (f *fakeControl) cancelCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.cancels)
}

type fakeSubmitter struct {
	mu   sync.Mutex
	fail error
	keys []string
}

func (f *fakeSubmitter) SubmitContinuation(_ context.Context, intent ContinuationIntent) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, intent.IdempotencyKey)
	if f.fail != nil {
		return "", f.fail
	}
	return "turn-for-" + intent.ID, nil
}

func (f *fakeSubmitter) submitted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keys...)
}

type fakePublisher struct {
	mu   sync.Mutex
	fail error
	keys []string
}

func (f *fakePublisher) Publish(_ context.Context, event Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.keys = append(f.keys, event.Key)
	return nil
}

type harness struct {
	t         *testing.T
	ctx       context.Context
	dsn       string
	pool      *pgxpool.Pool
	repo      *PostgresRepository
	clock     *offsetClock
	auth      *fakeAuthority
	targets   *fakeTargets
	enf       *fakeEnforcement
	checker   *fakeChecker
	svc       *Service
	policies  *PolicyService
	principal identity.Principal
	version   map[string]int64
}

const testLease = 30 * time.Second

func newHarness(t *testing.T) *harness {
	t.Helper()
	dsn := pgtest.Isolated(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	h := &harness{t: t, ctx: ctx, dsn: dsn, pool: pool, clock: &offsetClock{}, principal: identity.Principal{SubjectID: "user-1"}, version: map[string]int64{}}
	h.repo, err = NewPostgresRepositoryWithClock(pool, h.clock)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.repo.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	h.auth = &fakeAuthority{h: h, fusionMain: true}
	h.targets = &fakeTargets{facts: map[string]Participant{}}
	h.enf = &fakeEnforcement{h: h}
	h.checker = &fakeChecker{verdict: AuthorityVerdict{Valid: true}}
	h.svc, err = New(Config{Repository: h.repo, Authority: h.auth, Targets: h.targets, Enforcement: h.enf, Checker: h.checker,
		ProofMaxAge: time.Minute, LeaseTTL: testLease, Owner: "test-owner"})
	if err != nil {
		t.Fatal(err)
	}
	h.policies, err = NewPolicyService(h.repo, allowAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	h.setPolicy("ws-1", testLimits(), true)
	return h
}

func (h *harness) setPolicy(workspaceID string, limits Limits, enabled bool) Policy {
	h.t.Helper()
	policy, err := h.policies.Save(h.ctx, h.principal, PolicyWrite{OrganizationID: "org-1", WorkspaceID: workspaceID, ExpectedVersion: h.version[workspaceID], Enabled: enabled, Limits: limits})
	if err != nil {
		h.t.Fatalf("save policy: %v", err)
	}
	h.version[workspaceID] = policy.Version
	return policy
}

// addTarget registers live facts for a participant that match what OpenRoot
// expects for conversation convID.
func (h *harness) addTarget(workspaceID, convID, sessionID, agentID string) Participant {
	p := Participant{
		SessionID: sessionID, AgentID: agentID, ReleaseID: "rel-" + agentID, ReleaseVersion: "v1", ReleaseDigest: "digest-" + agentID,
		OwnerUserID: h.principal.SubjectID, OrganizationID: "org-1", WorkspaceID: workspaceID,
		Project:        ProjectRef{Authority: ProjectConversationWorkspace, ID: convID},
		Execution:      ExecutionTarget{Kind: TargetDevelopmentEnvironment, ID: "env-" + sessionID, Generation: 1},
		AudienceDigest: AudienceDigest(Audience{Kind: AudienceDirect, ID: h.principal.SubjectID}),
	}
	h.targets.mu.Lock()
	h.targets.facts[sessionID] = p
	h.targets.mu.Unlock()
	return p
}

// openRoot opens a root in ws-1 with sessions sess-a/sess-b (agents agent-a/agent-b).
func (h *harness) openRoot(convID, turnID string) Root {
	h.t.Helper()
	return h.openRootIn("ws-1", convID, turnID, "sess-a", "sess-b")
}

func (h *harness) openRootIn(workspaceID, convID, turnID string, sessions ...string) Root {
	h.t.Helper()
	for _, s := range sessions {
		h.addTarget(workspaceID, convID, s, "agent-"+s)
	}
	root, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof:      RootProofRequest{Source: SourceWebTurn, WorkspaceID: workspaceID, ConversationID: convID, TurnID: turnID},
		SessionIDs: sessions,
	})
	if err != nil {
		h.t.Fatalf("open root: %v", err)
	}
	return root
}

func inputSHA(id string) string {
	sum := sha256.Sum256([]byte("input:" + id))
	return hex.EncodeToString(sum[:])
}

func (h *harness) admitReq(root Root, id, session string) AdmitRequest {
	return AdmitRequest{RootID: root.ID, DelegationID: id, CoordinatorID: root.CoordinatorID, TargetSessionID: session, InputSHA256: inputSHA(id)}
}

func (h *harness) admit(root Root, id, session string) Admission {
	h.t.Helper()
	a, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root, id, session))
	if err != nil {
		h.t.Fatalf("admit %s: %v", id, err)
	}
	return a
}

// dispatch admits and begins dispatch (Start "sent").
func (h *harness) dispatch(root Root, id, session string) Delegation {
	h.t.Helper()
	a := h.admit(root, id, session)
	d, err := h.svc.BeginDispatch(h.ctx, id, a.Delegation.Fence)
	if err != nil {
		h.t.Fatalf("begin dispatch %s: %v", id, err)
	}
	return d
}

func (h *harness) root(id string) Root {
	h.t.Helper()
	r, err := h.repo.GetRoot(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func (h *harness) delegation(id string) Delegation {
	h.t.Helper()
	d, err := h.repo.GetDelegation(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return d
}

// assertRootConsistent re-derives the root counters from the delegation rows.
func (h *harness) assertRootConsistent(rootID string) {
	h.t.Helper()
	root := h.root(rootID)
	ds, err := h.repo.ListDelegations(h.ctx, rootID)
	if err != nil {
		h.t.Fatal(err)
	}
	var active int
	var reservedT, reservedC, settledT, settledC int64
	for _, d := range ds {
		if d.SlotHeld {
			active++
		}
		reservedT += d.ReservedTokens
		reservedC += d.ReservedCostMicros
		settledT += d.SettledTokens
		settledC += d.SettledCostMicros
	}
	if root.AdmittedCount != len(ds) || root.ActiveCount != active || root.ReservedTokens != reservedT || root.ReservedCostMicros != reservedC ||
		root.SettledTokens != settledT || root.SettledCostMicros != settledC {
		h.t.Fatalf("root counters diverge from rows: root=%+v rows: n=%d active=%d reserved=%d/%d settled=%d/%d",
			root, len(ds), active, reservedT, reservedC, settledT, settledC)
	}
}

func evidence(state DelegationState, completion string, usage Usage) TerminalEvidence {
	return TerminalEvidence{CompletionID: completion, State: state, ExecutionID: "exec-" + completion, Usage: usage}
}

func knownUsage(tokens, cost int64) Usage {
	return Usage{TokensKnown: true, Tokens: tokens, CostKnown: true, CostMicros: cost, Currency: "USD"}
}

// holdRow locks rows in a separate transaction until release is called.
func (h *harness) holdRow(sql string, args ...any) (release func()) {
	h.t.Helper()
	tx, err := h.pool.Begin(h.ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	rows, err := tx.Query(h.ctx, sql, args...)
	if err != nil {
		h.t.Fatal(err)
	}
	rows.Close()
	var once sync.Once
	release = func() { once.Do(func() { _ = tx.Commit(h.ctx) }) }
	h.t.Cleanup(release)
	return release
}

func (h *harness) holdRoot(rootID string) func() {
	return h.holdRow(`SELECT id FROM collaboration_roots WHERE id = $1 FOR UPDATE`, rootID)
}

// waitBlocked waits until some session of this database is waiting on a lock.
func (h *harness) waitBlocked() {
	h.t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var n int
		if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
			h.t.Fatal(err)
		}
		if n > 0 {
			return
		}
		select {
		case <-deadline.C:
			h.t.Fatal("no session ever blocked on a lock")
		case <-ticker.C:
		}
	}
}

// blockedCall runs fn while the given lock is held: it waits until fn is really
// blocked, runs advance (time passes while blocked), releases the lock and
// returns fn's error.
func (h *harness) blockedCall(release func(), advance func(), fn func() error) error {
	h.t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	h.waitBlocked()
	advance()
	release()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		h.t.Fatal("blocked call never returned")
		return nil
	}
}

func (h *harness) count(sql string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(h.ctx, sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func mustIs(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// claim claims exactly the wanted delegation the way a reconciler would.
func (h *harness) claim(id string) Delegation {
	h.t.Helper()
	claimed, err := h.repo.ClaimDelegations(h.ctx, "test-reconciler", testLease, 100)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, d := range claimed {
		if d.ID == id {
			return d
		}
	}
	h.t.Fatalf("delegation %s was not claimable: %v", id, claimed)
	return Delegation{}
}
