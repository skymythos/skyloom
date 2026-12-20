package taskpolicy

import (
	"context"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
)

func TestModelAuthorizerEnforcesCurrentMonthQuota(t *testing.T) {
	now := time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC)
	authorizer := ModelAuthorizer{
		Policies: policyLister{values: []modelpolicy.ModelPolicy{{ModelKey: "gateway:model", Enabled: true, MonthlyTokenLimit: 100}}},
		Runs:     runLister{values: []observabilityrun.Run{{ModelID: "model", StartedAt: now, InputTokens: 60, OutputTokens: 40}}},
		Now:      func() time.Time { return now },
	}
	if err := authorizer.AuthorizeTaskModel(t.Context(), iam.Principal{}, "workspace", "gateway", "model"); !errors.Is(err, ErrTokenExhausted) {
		t.Fatalf("AuthorizeTaskModel() error = %v", err)
	}
}

func TestModelAuthorizerAllowsUnconfiguredModel(t *testing.T) {
	authorizer := ModelAuthorizer{Policies: policyLister{}}
	if err := authorizer.AuthorizeTaskModel(t.Context(), iam.Principal{}, "workspace", "gateway", "model"); err != nil {
		t.Fatalf("AuthorizeTaskModel() error = %v", err)
	}
}

type policyLister struct {
	values []modelpolicy.ModelPolicy
	err    error
}

func (lister policyLister) ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error) {
	return lister.values, lister.err
}

type runLister struct{ values []observabilityrun.Run }

func (lister runLister) ListObservabilityRuns(context.Context, string) ([]observabilityrun.Run, error) {
	return lister.values, nil
}
