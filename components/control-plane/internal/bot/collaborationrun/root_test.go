package collaborationrun

import (
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestMigrateIsIdempotent(t *testing.T) {
	h := newHarness(t)
	if err := h.repo.Migrate(h.ctx); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestPolicyIsRequiredExplicitAndVersioned(t *testing.T) {
	h := newHarness(t)
	h.addTarget("ws-2", "conv-x", "sess-a", "agent-a")
	// No policy for ws-2: new automatic collaboration is rejected, nothing is seeded.
	_, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-2", ConversationID: "conv-x", TurnID: "t1"}, SessionIDs: []string{"sess-a"}})
	mustIs(t, err, ErrPolicyMissing)
	if n := h.count(`SELECT count(*) FROM collaboration_roots`); n != 0 {
		t.Fatalf("a rejected open must not create a root, got %d", n)
	}

	h.setPolicy("ws-2", testLimits(), false)
	_, err = h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-2", ConversationID: "conv-x", TurnID: "t1"}, SessionIDs: []string{"sess-a"}})
	mustIs(t, err, ErrPolicyDisabled)

	// Compare-and-swap: a stale expected version conflicts.
	_, err = h.policies.Save(h.ctx, h.principal, PolicyWrite{OrganizationID: "org-1", WorkspaceID: "ws-2", ExpectedVersion: 0, Enabled: true, Limits: testLimits()})
	mustIs(t, err, ErrConflict)
	invalid := testLimits()
	invalid.MaxDepth = 2
	_, err = h.policies.Save(h.ctx, h.principal, PolicyWrite{OrganizationID: "org-1", WorkspaceID: "ws-2", ExpectedVersion: 1, Enabled: true, Limits: invalid})
	mustIs(t, err, ErrInvalid)

	saved := h.setPolicy("ws-2", testLimits(), true)
	if saved.Version != 2 {
		t.Fatalf("version = %d, want 2", saved.Version)
	}
	current, err := h.policies.Current(h.ctx, h.principal, "org-1", "ws-2")
	if err != nil || current.Version != 2 || !current.Enabled || current.CreatedAt.IsZero() {
		t.Fatalf("current = %+v %v", current, err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_policy_versions WHERE workspace_id = 'ws-2'`); n != 2 {
		t.Fatalf("policy versions must be immutable rows, got %d", n)
	}
}

func TestPolicyAuthorizationDenialVersusDependencyFailure(t *testing.T) {
	h := newHarness(t)
	dependency := errors.New("iam database is down")
	for name, tc := range map[string]struct {
		writeErr error
		wantDep  bool
	}{
		"denied":     {errors.Join(ErrForbidden, errors.New("not a workspace admin")), false},
		"dependency": {dependency, true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, err := NewPolicyService(h.repo, allowAuthorizer{writeErr: tc.writeErr, readErr: tc.writeErr})
			if err != nil {
				t.Fatal(err)
			}
			for _, call := range []func() error{
				func() error {
					_, err := svc.Save(h.ctx, h.principal, PolicyWrite{OrganizationID: "org-1", WorkspaceID: "ws-9", Enabled: true, Limits: testLimits()})
					return err
				},
				func() error { _, err := svc.Current(h.ctx, h.principal, "org-1", "ws-1"); return err },
			} {
				err := call()
				if tc.wantDep {
					if !errors.Is(err, ErrAuthorityDependency) || !errors.Is(err, dependency) || errors.Is(err, ErrForbidden) {
						t.Fatalf("dependency failure must stay a dependency failure with its cause, got %v", err)
					}
				} else if !errors.Is(err, ErrForbidden) || errors.Is(err, ErrAuthorityDependency) {
					t.Fatalf("denial = %v", err)
				}
			}
		})
	}
	if n := h.count(`SELECT count(*) FROM collaboration_policy_versions WHERE workspace_id = 'ws-9'`); n != 0 {
		t.Fatalf("unauthorized write persisted %d versions", n)
	}
	if _, err := h.policies.Save(h.ctx, identity.Principal{}, PolicyWrite{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("anonymous save = %v", err)
	}
}

func TestOpenRootFreezesPolicyLimitsAndReplaysByRequestKey(t *testing.T) {
	h := newHarness(t)
	root := h.openRoot("conv-1", "turn-1")
	if root.State != RootActive || root.PolicyVersion != 1 || root.Limits != testLimits() {
		t.Fatalf("root = %+v", root)
	}
	if !root.DeadlineAt.Equal(root.CreatedAt.Add(root.Limits.RootTTL)) {
		t.Fatalf("deadline %v not created+ttl", root.DeadlineAt)
	}
	participants, err := h.repo.ListParticipants(h.ctx, root.ID)
	if err != nil || len(participants) != 2 {
		t.Fatalf("participants = %v %v", participants, err)
	}

	// A later policy version never rewrites a running root.
	changed := testLimits()
	changed.MaxTotalTokens = 5000
	h.setPolicy("ws-1", changed, true)
	if got := h.root(root.ID); got.Limits != testLimits() || got.PolicyVersion != 1 || !got.DeadlineAt.Equal(root.DeadlineAt) {
		t.Fatalf("policy/deadline were not frozen: %+v", got)
	}

	// Identical request replays the same root.
	replay, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1"}, SessionIDs: []string{"sess-a", "sess-b"}})
	if err != nil || replay.ID != root.ID {
		t.Fatalf("replay = %+v %v", replay, err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_roots`); n != 1 {
		t.Fatalf("replay created %d roots", n)
	}

	// Same request key with a different proof digest is a conflict.
	h.auth.mutate = func(p *RootProof) { p.ProofDigest = "different" }
	_, err = h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1"}, SessionIDs: []string{"sess-a", "sess-b"}})
	mustIs(t, err, ErrIdempotencyConflict)
}

func TestOpenRootOnlyOneLiveRootPerConversation(t *testing.T) {
	h := newHarness(t)
	h.openRoot("conv-1", "turn-1")
	h.addTarget("ws-1", "conv-1", "sess-a", "agent-sess-a")
	_, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-2"}, SessionIDs: []string{"sess-a"}})
	mustIs(t, err, ErrRootExists)
}

func TestOpenRootRejectsIllegitimateRootsAndBadTargets(t *testing.T) {
	h := newHarness(t)
	open := func(sessions ...string) error {
		_, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
			Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1"}, SessionIDs: sessions})
		return err
	}
	h.addTarget("ws-1", "conv-1", "sess-a", "agent-a")

	h.auth.mutate = func(p *RootProof) { p.FromContinuation = true }
	mustIs(t, open("sess-a"), ErrRootFromContinuation)
	h.auth.mutate = func(p *RootProof) { p.HumanRequest = false }
	mustIs(t, open("sess-a"), ErrRootAuthorityRejected)
	h.auth.mutate = func(p *RootProof) { p.OwnerUserID = "someone-else" }
	mustIs(t, open("sess-a"), ErrRootAuthorityRejected)
	h.auth.mutate = func(p *RootProof) { p.Audience = Audience{Kind: AudienceGroup, ID: "g"} }
	mustIs(t, open("sess-a"), ErrGroupProofRequired)
	h.auth.mutate = nil

	h.auth.err = ErrRootAuthorityUnavailable
	mustIs(t, open("sess-a"), ErrRootAuthorityUnavailable)
	h.auth.err = errors.New("chat database down")
	err := open("sess-a")
	mustIs(t, err, ErrRootAuthorityUnavailable)
	h.auth.err = nil

	// The coordinator itself can never be a participant.
	h.targets.edit("sess-a", func(p *Participant) { p.AgentID = "coord-agent" })
	mustIs(t, open("sess-a"), ErrSelfDelegation)
	h.targets.edit("sess-a", func(p *Participant) { p.AgentID = "agent-a" })

	for name, mutate := range map[string]func(*Participant){
		"other owner":        func(p *Participant) { p.OwnerUserID = "user-2" },
		"other org":          func(p *Participant) { p.OrganizationID = "org-2" },
		"other workspace":    func(p *Participant) { p.WorkspaceID = "ws-2" },
		"other audience":     func(p *Participant) { p.AudienceDigest = "someone-elses-chat" },
		"missing release":    func(p *Participant) { p.ReleaseDigest = "" },
		"zero generation":    func(p *Participant) { p.Execution.Generation = 0 },
		"knowledge project":  func(p *Participant) { p.Project.Authority = "knowledge_project" },
		"unknown machine":    func(p *Participant) { p.Execution.Kind = "laptop" },
		"session id changed": func(p *Participant) { p.SessionID = "sess-zzz" },
	} {
		t.Run(name, func(t *testing.T) {
			h.addTarget("ws-1", "conv-1", "sess-a", "agent-a")
			h.targets.edit("sess-a", mutate)
			mustIs(t, open("sess-a"), ErrTargetMismatch)
		})
	}
	h.addTarget("ws-1", "conv-1", "sess-a", "agent-a")
	h.targets.err = errors.New("release registry down")
	mustIs(t, open("sess-a"), ErrTargetUnavailable)
	h.targets.err = nil
	mustIs(t, open(), ErrInvalid)
	mustIs(t, open("sess-a", "sess-a"), ErrInvalid)

	if n := h.count(`SELECT count(*) FROM collaboration_roots`); n != 0 {
		t.Fatalf("rejected opens created %d roots", n)
	}
	if err := open("sess-a"); err != nil {
		t.Fatalf("legitimate open failed after the negatives: %v", err)
	}
}

func TestOpenRootRefusesOtherPrincipalsWorkspaceProof(t *testing.T) {
	h := newHarness(t)
	h.addTarget("ws-1", "conv-1", "sess-a", "agent-a")
	other := identity.Principal{SubjectID: "user-2"}
	// The authority binds the proof to the caller; targets owned by user-1 do
	// not match user-2 as owner.
	_, err := h.svc.OpenRoot(h.ctx, other, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1"}, SessionIDs: []string{"sess-a"}})
	mustIs(t, err, ErrTargetMismatch)
}

func TestWindowUnitIsFixedAndPolicyCurrencySwitchIsRefused(t *testing.T) {
	h := newHarness(t)
	h.openRoot("conv-1", "turn-1")

	// A different workspace with another currency for the same owner is refused
	// and audited; it does not open a fresh window.
	cny := testLimits()
	cny.Currency = "CNY"
	h.setPolicy("ws-2", cny, true)
	h.addTarget("ws-2", "conv-2", "sess-c", "agent-c")
	req := OpenRootRequest{Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-2", ConversationID: "conv-2", TurnID: "turn-9"}, SessionIDs: []string{"sess-c"}}
	_, err := h.svc.OpenRoot(h.ctx, h.principal, req)
	mustIs(t, err, ErrCurrencyMismatch)
	if n := h.count(`SELECT count(*) FROM collaboration_outbox WHERE event_type = 'window.currency_mismatch'`); n != 1 {
		t.Fatalf("currency mismatch audit events = %d, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_roots`); n != 1 {
		t.Fatalf("mismatch created a root: %d", n)
	}

	// Switching the same workspace policy USD -> EUR must not reset the window either.
	eur := testLimits()
	eur.Currency = "EUR"
	h.setPolicy("ws-1", eur, true)
	h.addTarget("ws-1", "conv-3", "sess-d", "agent-d")
	_, err = h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-3", TurnID: "turn-3"}, SessionIDs: []string{"sess-d"}})
	mustIs(t, err, ErrCurrencyMismatch)

	// Restoring the original unit works again, and the unit never changed.
	h.setPolicy("ws-1", testLimits(), true)
	if _, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-3", TurnID: "turn-3"}, SessionIDs: []string{"sess-d"}}); err != nil {
		t.Fatalf("open with the established unit: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM collaboration_window_units WHERE currency <> 'USD'`); n != 0 {
		t.Fatalf("a window unit was replaced: %d", n)
	}
}

func TestWindowUsageSurvivesNewRootsPolicyVersionsAndWorkspaces(t *testing.T) {
	h := newHarness(t)
	limits := testLimits()
	limits.MaxTotalDelegations, limits.MaxConcurrency = 4, 4
	limits.MaxTotalTokens, limits.MaxTotalCostMicros = 4000, 4000
	limits.WindowMaxDelegations, limits.WindowMaxTokens, limits.WindowMaxCostMicros = 4, 4000, 4000
	limits.WindowMaxRoots = 3
	h.setPolicy("ws-1", limits, true)
	h.setPolicy("ws-2", limits, true)

	root1 := h.openRoot("conv-1", "turn-1")
	for i := 0; i < 4; i++ {
		h.admit(root1, "w1-"+string(rune('a'+i)), "sess-a")
	}
	if _, err := h.svc.CancelRoot(h.ctx, h.principal, root1.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if h.root(root1.ID).State != RootCancelled {
		t.Fatalf("a root with only admitted rows must drain immediately, got %s", h.root(root1.ID).State)
	}

	// New rootId, new policy version: the owner window is still exhausted.
	h.setPolicy("ws-1", limits, true)
	root2 := h.openRoot("conv-2", "turn-2")
	_, err := h.svc.Admit(h.ctx, h.principal, h.admitReq(root2, "w2-a", "sess-a"))
	mustIs(t, err, ErrWindowLimit)

	// Another workspace of the same organization shares the owner window.
	root3 := h.openRootIn("ws-2", "conv-3", "turn-3", "sess-e", "sess-f")
	_, err = h.svc.Admit(h.ctx, h.principal, h.admitReq(root3, "w3-a", "sess-e"))
	mustIs(t, err, ErrWindowLimit)
	h.assertRootConsistent(root2.ID)
	h.assertRootConsistent(root3.ID)

	// The window caps the number of roots too: root1, root2, root3 used all 3.
	for _, id := range []string{root2.ID, root3.ID} {
		if _, err := h.svc.CancelRoot(h.ctx, h.principal, id, "done"); err != nil {
			t.Fatal(err)
		}
	}
	h.addTarget("ws-1", "conv-4", "sess-g", "agent-g")
	_, err = h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-4", TurnID: "turn-4"}, SessionIDs: []string{"sess-g"}})
	mustIs(t, err, ErrWindowLimit)

	// The window is a fixed UTC day: it resets only when the day rolls over.
	h.clock.Advance(25 * time.Hour)
	h.addTarget("ws-1", "conv-4", "sess-g", "agent-g")
	root4, err := h.svc.OpenRoot(h.ctx, h.principal, OpenRootRequest{
		Proof: RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws-1", ConversationID: "conv-4", TurnID: "turn-4"}, SessionIDs: []string{"sess-g"}})
	if err != nil {
		t.Fatalf("new day must have a fresh window: %v", err)
	}
	h.admit(root4, "w4-a", "sess-g")
}
