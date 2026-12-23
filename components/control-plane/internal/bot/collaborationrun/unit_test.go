package collaborationrun

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestCheckedArithmeticRejectsOverflowAndNegatives(t *testing.T) {
	if _, err := checkedAdd(math.MaxInt64, 1); !errors.Is(err, ErrOverflow) {
		t.Fatalf("checkedAdd overflow = %v", err)
	}
	if _, err := checkedAdd(MaxAmount*1024+1, 0); !errors.Is(err, ErrOverflow) {
		t.Fatalf("checkedAdd oversized = %v", err)
	}
	if _, err := checkedAdd(-1, 5); !errors.Is(err, ErrInvalid) {
		t.Fatalf("checkedAdd negative = %v", err)
	}
	if got, err := checkedAdd(MaxAmount, MaxAmount); err != nil || got != 2*MaxAmount {
		t.Fatalf("checkedAdd valid = %d %v", got, err)
	}
	if _, err := checkedMul(math.MaxInt64/2+1, 2); !errors.Is(err, ErrOverflow) {
		t.Fatalf("checkedMul overflow = %v", err)
	}
	if got, err := checkedMul(0, math.MaxInt64); err != nil || got != 0 {
		t.Fatalf("checkedMul zero = %d %v", got, err)
	}
	if fits(5, 1, 5) || !fits(4, 1, 5) || fits(6, 0, 5) || fits(-1, 1, 5) {
		t.Fatal("fits boundary is wrong")
	}
	// The subtraction form must not wrap for values near int64 max.
	if fits(math.MaxInt64-1, 5, math.MaxInt64) {
		t.Fatal("fits accepted an amount that exceeds the limit")
	}
}

func TestSettlementIsConservativeAndNeverErasesOverage(t *testing.T) {
	if c, o := settlement(1000, false, 0); c != 1000 || o != 0 {
		t.Fatalf("unknown usage must charge the full reservation, got %d/%d", c, o)
	}
	if c, o := settlement(1000, true, 400); c != 400 || o != 0 {
		t.Fatalf("known lower usage charges actual, got %d/%d", c, o)
	}
	if c, o := settlement(1000, true, 1500); c != 1500 || o != 500 {
		t.Fatalf("overage must be charged and recorded, got %d/%d", c, o)
	}
	if c, o := settlement(1000, true, -1); c != 1000 || o != 0 {
		t.Fatalf("negative report is unusable, got %d/%d", c, o)
	}
}

func TestAssessUsageCurrencyUnitsAndAnomalies(t *testing.T) {
	cases := []struct {
		name    string
		usage   Usage
		known   bool
		review  bool
		anomaly string
		tokens  int64
		cost    int64
	}{
		{"exact", knownUsage(400, 300), true, false, "", 400, 300},
		{"unknown", Usage{}, false, false, anomalyUnknown, 1000, 1000},
		{"tokens only", Usage{TokensKnown: true, Tokens: 10}, false, false, anomalyUnknown, 10, 1000},
		{"overage", knownUsage(1500, 300), true, false, anomalyOverage, 1500, 300},
		{"currency mismatch keeps full reservation", Usage{TokensKnown: true, Tokens: 100, CostKnown: true, CostMicros: 90000, Currency: "CNY"}, false, true, anomalyCurrencyChange, 100, 1000},
		{"currency missing", Usage{CostKnown: true, CostMicros: 5}, false, true, anomalyCurrencyMiss, 1000, 1000},
		{"cost out of range", Usage{CostKnown: true, CostMicros: MaxAmount + 1, Currency: "USD"}, false, true, anomalyOutOfRange, 1000, 1000},
		{"tokens negative", Usage{TokensKnown: true, Tokens: -5}, false, true, anomalyOutOfRange, 1000, 1000},
		{"tokens beyond int64 sums", Usage{TokensKnown: true, Tokens: math.MaxInt64, CostKnown: true, CostMicros: 1, Currency: "USD"}, false, true, anomalyOutOfRange, 1000, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := assessUsage(tc.usage, 1000, 1000, "USD")
			if a.known != tc.known || a.review != tc.review || a.anomaly != tc.anomaly || a.tokensCharged != tc.tokens || a.costCharged != tc.cost {
				t.Fatalf("assess = %+v", a)
			}
		})
	}
}

func TestDelegationStateUnknownValuesAreNeverTerminal(t *testing.T) {
	for _, state := range []DelegationState{"", "future_state", "SUCCEEDED", "done"} {
		if state.Terminal() || state.HoldsSlot() || state.RealTerminal() || state.Known() {
			t.Fatalf("state %q must not be terminal, slot-holding or known", state)
		}
	}
	for _, state := range []DelegationState{DelegationSucceeded, DelegationFailed, DelegationCancelled, DelegationExpired, DelegationAbandoned} {
		if !state.Terminal() || state.HoldsSlot() {
			t.Fatalf("state %q must be terminal", state)
		}
	}
	for _, state := range []DelegationState{DelegationAdmitted, DelegationDispatching, DelegationAccepted, DelegationWaitingInput, DelegationCancelling, DelegationUnknown} {
		if state.Terminal() || !state.HoldsSlot() || state.RealTerminal() {
			t.Fatalf("state %q must hold its slot", state)
		}
	}
	// Only a remote execution can report these; abandoned is a local decision.
	if DelegationAbandoned.RealTerminal() {
		t.Fatal("abandoned is not a real terminal report")
	}
}

func TestLimitsValidateRejectsUnboundedAndInconsistentValues(t *testing.T) {
	if err := testLimits().Validate(); err != nil {
		t.Fatalf("valid limits rejected: %v", err)
	}
	mutations := map[string]func(*Limits){
		"zero concurrency":         func(l *Limits) { l.MaxConcurrency = 0 },
		"concurrency over total":   func(l *Limits) { l.MaxConcurrency = l.MaxTotalDelegations + 1 },
		"depth two":                func(l *Limits) { l.MaxDepth = 2 },
		"depth zero":               func(l *Limits) { l.MaxDepth = 0 },
		"negative rework":          func(l *Limits) { l.MaxReworkPerTask = -1 },
		"zero tokens":              func(l *Limits) { l.MaxTotalTokens = 0 },
		"tokens beyond cap":        func(l *Limits) { l.MaxTotalTokens = MaxAmount + 1 },
		"zero cost":                func(l *Limits) { l.MaxTotalCostMicros = 0 },
		"lowercase currency":       func(l *Limits) { l.Currency = "usd" },
		"empty currency":           func(l *Limits) { l.Currency = "" },
		"zero ttl":                 func(l *Limits) { l.RootTTL = 0 },
		"sub-second ttl":           func(l *Limits) { l.RootTTL = 1500 * time.Millisecond },
		"reserve over total":       func(l *Limits) { l.ReserveTokens = l.MaxTotalTokens + 1 },
		"zero reserve":             func(l *Limits) { l.ReserveCostMicros = 0 },
		"window below one root":    func(l *Limits) { l.WindowMaxTokens = l.MaxTotalTokens - 1 },
		"window delegations below": func(l *Limits) { l.WindowMaxDelegations = l.MaxTotalDelegations - 1 },
		"zero window roots":        func(l *Limits) { l.WindowMaxRoots = 0 },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			l := testLimits()
			mutate(&l)
			if err := l.Validate(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Validate = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestEnforcementProofZeroValueNeverCovers(t *testing.T) {
	now := time.Now()
	target := ExecutionTarget{Kind: TargetDevelopmentEnvironment, ID: "env", Generation: 1}
	limits := ExecutionLimits{DeadlineAt: now.Add(time.Hour), MaxTokens: 1000, MaxCostMicros: 1000, Currency: "USD"}
	if err := (EnforcementProof{}).covers(target, limits, now); !errors.Is(err, ErrEnforcementUnavailable) {
		t.Fatalf("zero proof covers = %v", err)
	}
	good := EnforcementProof{Contract: "c", Target: target, DeadlineEnforced: true, TokenCapEnforced: true, CostCapEnforced: true,
		MaxTokens: 1000, MaxCostMicros: 1000, Currency: "USD", ExpiresAt: now.Add(time.Minute)}
	if err := good.covers(target, limits, now); err != nil {
		t.Fatalf("good proof rejected: %v", err)
	}
	mutations := map[string]func(*EnforcementProof){
		"deadline not enforced": func(p *EnforcementProof) { p.DeadlineEnforced = false },
		"token cap missing":     func(p *EnforcementProof) { p.TokenCapEnforced = false },
		"cost cap missing":      func(p *EnforcementProof) { p.CostCapEnforced = false },
		"no contract":           func(p *EnforcementProof) { p.Contract = "" },
		"other target":          func(p *EnforcementProof) { p.Target.Generation = 2 },
		"other currency":        func(p *EnforcementProof) { p.Currency = "CNY" },
		"expired":               func(p *EnforcementProof) { p.ExpiresAt = now },
		"cap above reservation": func(p *EnforcementProof) { p.MaxTokens = 1001 },
		"zero cap":              func(p *EnforcementProof) { p.MaxCostMicros = 0 },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			p := good
			mutate(&p)
			if err := p.covers(target, limits, now); !errors.Is(err, ErrEnforcementUnavailable) {
				t.Fatalf("covers = %v", err)
			}
		})
	}
}

func TestRootProofValidation(t *testing.T) {
	now := time.Now()
	principal := identity.Principal{SubjectID: "user-1"}
	request := RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn"}
	base := RootProof{
		Source: SourceWebTurn, HumanRequest: true, RootRequestKey: "k", OwnerUserID: "user-1", OrganizationID: "org", WorkspaceID: "ws",
		ConversationID: "conv", TurnID: "turn", MessageID: "m", CoordinatorID: "coord", Project: ProjectRef{Authority: ProjectConversationWorkspace, ID: "conv"},
		Audience: Audience{Kind: AudienceDirect, ID: "user-1"}, ProofDigest: "d", ObservedAt: now,
	}
	if err := base.validate(principal, request, now, time.Minute); err != nil {
		t.Fatalf("base proof rejected: %v", err)
	}
	cases := map[string]struct {
		mutate func(*RootProof)
		want   error
	}{
		"continuation cannot be a root": {func(p *RootProof) { p.FromContinuation = true }, ErrRootFromContinuation},
		"not a human request":           {func(p *RootProof) { p.HumanRequest = false }, ErrRootAuthorityRejected},
		"owner differs from caller":     {func(p *RootProof) { p.OwnerUserID = "user-2" }, ErrRootAuthorityRejected},
		"turn differs":                  {func(p *RootProof) { p.TurnID = "other" }, ErrRootAuthorityRejected},
		"stale proof":                   {func(p *RootProof) { p.ObservedAt = now.Add(-time.Hour) }, ErrRootAuthorityRejected},
		"future proof":                  {func(p *RootProof) { p.ObservedAt = now.Add(time.Hour) }, ErrRootAuthorityRejected},
		"missing coordinator":           {func(p *RootProof) { p.CoordinatorID = "" }, ErrRootAuthorityRejected},
		"knowledge project authority":   {func(p *RootProof) { p.Project.Authority = "knowledge_project" }, ErrRootAuthorityRejected},
		"web with group audience":       {func(p *RootProof) { p.Audience.Kind = AudienceGroup }, ErrGroupProofRequired},
		"web with IM evidence":          {func(p *RootProof) { p.IM = &IMEvidence{} }, ErrRootAuthorityRejected},
		"web forged as an IM message": {func(p *RootProof) {
			p.IM = &IMEvidence{ConnectionID: "c", ExternalChatID: "chat", ExternalMessageID: "m-im", SenderHumanID: "user-1", SenderVerified: true}
		}, ErrRootAuthorityRejected},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := base
			tc.mutate(&p)
			if err := p.validate(principal, request, now, time.Minute); !errors.Is(err, tc.want) {
				t.Fatalf("validate = %v, want %v", err, tc.want)
			}
		})
	}

	bound := base
	bound.IM = &IMEvidence{ConnectionID: "c", ExternalChatID: "chat", SenderHumanID: "user-1", SenderVerified: true}
	bound.RootRequestKey = "web-im:direct"
	if err := bound.validate(principal, request, now, time.Minute); err != nil {
		t.Fatalf("bound direct web continuation rejected: %v", err)
	}
	bound.IM.PrimaryBotSelected = true
	if err := bound.validate(principal, request, now, time.Minute); !errors.Is(err, ErrRootAuthorityRejected) {
		t.Fatalf("web continuation claimed an IM primary bot: %v", err)
	}
	groupBound := base
	groupBound.IM = &IMEvidence{ConnectionID: "c", ExternalChatID: "chat", SenderHumanID: "user-1", SenderVerified: true}
	groupBound.Audience = Audience{Kind: AudienceGroup, ID: "group-chat"}
	groupBound.Group = &GroupProof{Verified: true, MemberVerified: true, ExternalChatID: "chat"}
	groupBound.RootRequestKey = "web-im:group"
	if err := groupBound.validate(principal, request, now, time.Minute); err != nil {
		t.Fatalf("bound group web continuation rejected: %v", err)
	}
	groupBound.Audience.ID = "user-1"
	if err := groupBound.validate(principal, request, now, time.Minute); !errors.Is(err, ErrRootAuthorityRejected) {
		t.Fatalf("group continuation expanded to the person: %v", err)
	}

	im := base
	im.Source = SourceIMMessage
	im.IM = &IMEvidence{ConnectionID: "c", ExternalChatID: "chat", ExternalMessageID: "m1", SenderHumanID: "user-1", SenderVerified: true}
	imRequest := request
	imRequest.Source = SourceIMMessage
	if err := im.validate(principal, imRequest, now, time.Minute); !errors.Is(err, ErrRootAuthorityUnavailable) {
		t.Fatalf("IM root without cross-app identity or a chosen primary Bot must ask for the primary Bot, got %v", err)
	}
	im.IM.PrimaryBotSelected = true
	if err := im.validate(principal, imRequest, now, time.Minute); err != nil {
		t.Fatalf("IM root with primary Bot rejected: %v", err)
	}
	im.IM.SenderVerified = false
	if err := im.validate(principal, imRequest, now, time.Minute); !errors.Is(err, ErrRootAuthorityRejected) {
		t.Fatalf("IM root with an unverified sender = %v", err)
	}
	group := im
	group.IM = &IMEvidence{ConnectionID: "c", ExternalChatID: "chat", ExternalMessageID: "m1", SenderHumanID: "user-1", SenderVerified: true, CrossAppMessageIdentity: true}
	group.Audience = Audience{Kind: AudienceGroup, ID: "chat"}
	if err := group.validate(principal, imRequest, now, time.Minute); !errors.Is(err, ErrGroupProofRequired) {
		t.Fatalf("group audience without proof = %v", err)
	}
	group.Group = &GroupProof{Verified: true, MemberVerified: true, ExternalChatID: "chat"}
	if err := group.validate(principal, imRequest, now, time.Minute); err != nil {
		t.Fatalf("verified group root rejected: %v", err)
	}
}

type nilSafeAuthorizer struct{}

func (nilSafeAuthorizer) AuthorizePolicyWrite(context.Context, identity.Principal, string, string) error {
	return nil
}
func (nilSafeAuthorizer) AuthorizePolicyRead(context.Context, identity.Principal, string, string) error {
	return nil
}

func TestConstructorsRejectMissingDependencies(t *testing.T) {
	var nilRepo *PostgresRepository
	var nilAuth *fakeAuthority
	good := Config{Repository: nilRepo, Authority: &fakeAuthority{}, Targets: &fakeTargets{}, Enforcement: &fakeEnforcement{}, Checker: &fakeChecker{},
		ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "o"}
	if _, err := New(good); !errors.Is(err, ErrInvalid) {
		t.Fatalf("typed-nil repository must be rejected, got %v", err)
	}
	good.Repository = &PostgresRepository{}
	for name, mutate := range map[string]func(*Config){
		"authority":   func(c *Config) { c.Authority = nil },
		"typed nil":   func(c *Config) { c.Authority = nilAuth },
		"targets":     func(c *Config) { c.Targets = nil },
		"enforcement": func(c *Config) { c.Enforcement = nil },
		"checker":     func(c *Config) { c.Checker = nil },
		"repository":  func(c *Config) { c.Repository = nil },
		"proof age":   func(c *Config) { c.ProofMaxAge = 0 },
		"lease":       func(c *Config) { c.LeaseTTL = 0 },
		"owner":       func(c *Config) { c.Owner = "" },
	} {
		t.Run(name, func(t *testing.T) {
			c := good
			mutate(&c)
			if _, err := New(c); !errors.Is(err, ErrInvalid) {
				t.Fatalf("New = %v, want ErrInvalid", err)
			}
		})
	}
	if _, err := New(good); err != nil {
		t.Fatalf("complete config rejected: %v", err)
	}
	if _, err := NewPostgresRepository(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil pool = %v", err)
	}
	if _, err := NewPolicyService(nil, nilSafeAuthorizer{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("policy service without store = %v", err)
	}
	if _, err := NewPolicyService(&PostgresRepository{}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("policy service without authorizer = %v", err)
	}
	rc := ReconcilerConfig{Repository: &PostgresRepository{}, Control: &fakeControl{}, Submitter: &fakeSubmitter{}, Checker: &fakeChecker{},
		Owner: "o", LeaseTTL: time.Second, PollInterval: time.Second, AuthorityInterval: time.Second, BatchSize: 10}
	if _, err := NewReconciler(rc); err != nil {
		t.Fatalf("complete reconciler rejected: %v", err)
	}
	for name, mutate := range map[string]func(*ReconcilerConfig){
		"control":   func(c *ReconcilerConfig) { c.Control = nil },
		"submitter": func(c *ReconcilerConfig) { c.Submitter = nil },
		"checker":   func(c *ReconcilerConfig) { c.Checker = nil },
		"repo":      func(c *ReconcilerConfig) { c.Repository = nil },
		"batch":     func(c *ReconcilerConfig) { c.BatchSize = 0 },
		"poll":      func(c *ReconcilerConfig) { c.PollInterval = 0 },
	} {
		t.Run("reconciler "+name, func(t *testing.T) {
			c := rc
			mutate(&c)
			if _, err := NewReconciler(c); !errors.Is(err, ErrInvalid) {
				t.Fatalf("NewReconciler = %v", err)
			}
		})
	}
}

func TestPolicyAuthorizationKeepsDenialAndDependencyFailureApart(t *testing.T) {
	root := errors.New("iam database unavailable")
	dependency := classifyAuthorization(root)
	if !errors.Is(dependency, ErrAuthorityDependency) || !errors.Is(dependency, root) || errors.Is(dependency, ErrForbidden) {
		t.Fatalf("dependency failure must keep its chain and never look like a denial: %v", dependency)
	}
	denied := classifyAuthorization(errors.Join(ErrForbidden, errors.New("not an admin")))
	if !errors.Is(denied, ErrForbidden) || errors.Is(denied, ErrAuthorityDependency) {
		t.Fatalf("authoritative denial = %v", denied)
	}
	if classifyAuthorization(nil) != nil {
		t.Fatal("nil must stay nil")
	}
}
