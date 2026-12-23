package collaborationrun

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

type BudgetMode string

const (
	BudgetHard BudgetMode = "hard"
	BudgetNone BudgetMode = "none"
)

// UnbudgetedLimits 保留并发和单层委派约束；共享次数、时长、token、费用全部关闭。
func UnbudgetedLimits() Limits {
	return Limits{BudgetMode: BudgetNone, MaxConcurrency: MaxParticipants, MaxDepth: DelegationDepth, MaxReworkPerTask: 1}
}

type Limits struct {
	BudgetMode           BudgetMode
	MaxConcurrency       int
	MaxTotalDelegations  int
	MaxDepth             int
	MaxReworkPerTask     int
	MaxContinuations     int
	MaxTotalTokens       int64
	MaxTotalCostMicros   int64
	Currency             string
	RootTTL              time.Duration
	ReserveTokens        int64
	ReserveCostMicros    int64
	WindowMaxRoots       int
	WindowMaxDelegations int
	WindowMaxTokens      int64
	WindowMaxCostMicros  int64
}

// Validate 将 none 的零预算与 hard 的完整正数预算区分；零值本身从不隐式启用无限额度。
func (l Limits) Validate() error {
	if l.BudgetMode == BudgetNone {
		if l.MaxConcurrency < 1 || l.MaxConcurrency > 64 || l.MaxDepth != DelegationDepth || l.MaxReworkPerTask < 0 || l.MaxReworkPerTask > 8 {
			return ErrInvalid
		}
		if l.MaxTotalDelegations != 0 || l.MaxContinuations != 0 || l.MaxTotalTokens != 0 || l.MaxTotalCostMicros != 0 || l.Currency != "" || l.RootTTL != 0 || l.ReserveTokens != 0 || l.ReserveCostMicros != 0 || l.WindowMaxRoots != 0 || l.WindowMaxDelegations != 0 || l.WindowMaxTokens != 0 || l.WindowMaxCostMicros != 0 {
			return ErrInvalid
		}
		return nil
	}
	if l.BudgetMode != "" && l.BudgetMode != BudgetHard {
		return ErrInvalid
	}
	switch {
	case l.MaxConcurrency < 1 || l.MaxConcurrency > 64:
		return fmt.Errorf("%w: maxConcurrency must be 1..64", ErrInvalid)
	case l.MaxTotalDelegations < 1 || l.MaxTotalDelegations > 1024:
		return fmt.Errorf("%w: maxTotalDelegations must be 1..1024", ErrInvalid)
	case l.MaxConcurrency > l.MaxTotalDelegations:
		return fmt.Errorf("%w: maxConcurrency exceeds maxTotalDelegations", ErrInvalid)
	case l.MaxDepth != DelegationDepth:
		return fmt.Errorf("%w: maxDepth must be %d in phase 1", ErrInvalid, DelegationDepth)
	case l.MaxReworkPerTask < 0 || l.MaxReworkPerTask > 8:
		return fmt.Errorf("%w: maxReworkPerTask must be 0..8", ErrInvalid)
	case l.MaxContinuations < 1 || l.MaxContinuations > 1024:
		return fmt.Errorf("%w: maxContinuations must be 1..1024", ErrInvalid)
	case l.MaxTotalTokens < 1 || l.MaxTotalTokens > MaxAmount:
		return fmt.Errorf("%w: maxTotalTokens is out of range", ErrInvalid)
	case l.MaxTotalCostMicros < 1 || l.MaxTotalCostMicros > MaxAmount:
		return fmt.Errorf("%w: maxTotalCostMicros is out of range", ErrInvalid)
	case !currencyPattern.MatchString(l.Currency):
		return fmt.Errorf("%w: currency must be an ISO-4217 style upper-case code", ErrInvalid)
	case l.RootTTL < time.Second || l.RootTTL > 7*24*time.Hour || l.RootTTL%time.Second != 0:
		return fmt.Errorf("%w: rootTTL must be whole seconds within 1s..7d", ErrInvalid)
	case l.ReserveTokens < 1 || l.ReserveTokens > l.MaxTotalTokens:
		return fmt.Errorf("%w: reserveTokens must be within 1..maxTotalTokens", ErrInvalid)
	case l.ReserveCostMicros < 1 || l.ReserveCostMicros > l.MaxTotalCostMicros:
		return fmt.Errorf("%w: reserveCostMicros must be within 1..maxTotalCostMicros", ErrInvalid)
	case l.WindowMaxRoots < 1 || l.WindowMaxRoots > 100000:
		return fmt.Errorf("%w: windowMaxRoots is out of range", ErrInvalid)
	case l.WindowMaxDelegations < l.MaxTotalDelegations || l.WindowMaxDelegations > 1000000:
		return fmt.Errorf("%w: windowMaxDelegations must cover one root", ErrInvalid)
	case l.WindowMaxTokens < l.MaxTotalTokens || l.WindowMaxTokens > MaxAmount:
		return fmt.Errorf("%w: windowMaxTokens must cover one root", ErrInvalid)
	case l.WindowMaxCostMicros < l.MaxTotalCostMicros || l.WindowMaxCostMicros > MaxAmount:
		return fmt.Errorf("%w: windowMaxCostMicros must cover one root", ErrInvalid)
	}
	worstTokens, err := checkedMul(l.ReserveTokens, int64(l.MaxTotalDelegations))
	if err != nil {
		return err
	}
	worstCost, err := checkedMul(l.ReserveCostMicros, int64(l.MaxTotalDelegations))
	if err != nil {
		return err
	}
	if worstTokens < 0 || worstCost < 0 {
		return ErrOverflow
	}
	return nil
}

// Policy is one immutable, versioned policy row. The head pointer selects the
// current version per organization+workspace.
type Policy struct {
	OrganizationID string
	WorkspaceID    string
	Version        int64
	Enabled        bool
	Limits         Limits
	UpdatedBy      string
	CreatedAt      time.Time
}

// PolicyWrite is the typed management write contract. ExpectedVersion is 0 for
// the first version and the current head version otherwise (compare-and-swap).
type PolicyWrite struct {
	OrganizationID  string
	WorkspaceID     string
	ExpectedVersion int64
	Enabled         bool
	Limits          Limits
}

func (w PolicyWrite) validate() error {
	if !validID(w.OrganizationID) || !validID(w.WorkspaceID) || w.ExpectedVersion < 0 {
		return ErrInvalid
	}
	return w.Limits.Validate()
}

// PolicyAuthorizer decides who may write or read a policy. It is a mandatory
// port so the management service cannot exist without a permission check.
// Contract: return nil to allow, an error wrapping ErrForbidden for an
// authoritative denial, and any other error for a dependency failure (for
// example a temporarily unavailable IAM database), which must never be read as
// "no permission".
type PolicyAuthorizer interface {
	AuthorizePolicyWrite(ctx context.Context, principal identity.Principal, organizationID, workspaceID string) error
	AuthorizePolicyRead(ctx context.Context, principal identity.Principal, organizationID, workspaceID string) error
}

// PolicyStore is the persistence contract of policy management. SavePolicy
// stamps CreatedAt from the trusted clock.
type PolicyStore interface {
	CurrentPolicy(ctx context.Context, organizationID, workspaceID string) (Policy, error)
	SavePolicy(ctx context.Context, policy Policy, expectedVersion int64) (Policy, error)
}

// PolicyService is the management service behind a future API/UI. It creates no
// default policy: without an explicit, enabled version new collaboration is
// rejected.
type PolicyService struct {
	store      PolicyStore
	authorizer PolicyAuthorizer
}

func NewPolicyService(store PolicyStore, authorizer PolicyAuthorizer) (*PolicyService, error) {
	if err := requireAll([]string{"policy store", "policy authorizer"}, store, authorizer); err != nil {
		return nil, err
	}
	return &PolicyService{store: store, authorizer: authorizer}, nil
}

// classifyAuthorization keeps the full error chain: an authoritative denial is
// ErrForbidden, everything else is a retryable ErrAuthorityDependency.
func classifyAuthorization(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrForbidden) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrAuthorityDependency, err)
}

func (s *PolicyService) Save(ctx context.Context, principal identity.Principal, write PolicyWrite) (Policy, error) {
	if principal.SubjectID == "" {
		return Policy{}, ErrForbidden
	}
	if err := write.validate(); err != nil {
		return Policy{}, err
	}
	if err := classifyAuthorization(s.authorizer.AuthorizePolicyWrite(ctx, principal, write.OrganizationID, write.WorkspaceID)); err != nil {
		return Policy{}, err
	}
	return s.store.SavePolicy(ctx, Policy{
		OrganizationID: write.OrganizationID,
		WorkspaceID:    write.WorkspaceID,
		Enabled:        write.Enabled,
		Limits:         write.Limits,
		UpdatedBy:      principal.SubjectID,
	}, write.ExpectedVersion)
}

func (s *PolicyService) Current(ctx context.Context, principal identity.Principal, organizationID, workspaceID string) (Policy, error) {
	if principal.SubjectID == "" || !validID(organizationID) || !validID(workspaceID) {
		return Policy{}, ErrForbidden
	}
	if err := classifyAuthorization(s.authorizer.AuthorizePolicyRead(ctx, principal, organizationID, workspaceID)); err != nil {
		return Policy{}, err
	}
	return s.store.CurrentPolicy(ctx, organizationID, workspaceID)
}

// isNil detects a nil interface or a typed-nil pointer stored in one.
func isNil(value any) bool {
	if value == nil {
		return true
	}
	return isNilReflect(value)
}

var errNilDependency = errors.New("nil dependency")

func requireAll(names []string, values ...any) error {
	var missing []string
	for i, value := range values {
		if isNil(value) {
			missing = append(missing, names[i])
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: missing %s: %v", ErrInvalid, strings.Join(missing, ", "), errNilDependency)
	}
	return nil
}
