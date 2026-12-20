// Package taskpolicy owns Task creation policies that must be shared by every
// transport. It keeps model enablement and monthly quota decisions out of HTTP.
package taskpolicy

import (
	"context"
	"errors"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
)

var (
	ErrUnavailable    = errors.New("workspace model policy is unavailable")
	ErrDisabled       = errors.New("model is disabled by workspace policy")
	ErrTokenExhausted = errors.New("workspace monthly model token quota is exhausted")
	ErrCostExhausted  = errors.New("workspace monthly model cost quota is exhausted")
)

type PolicyLister interface {
	ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error)
}

type RunLister interface {
	ListObservabilityRuns(context.Context, string) ([]observabilityrun.Run, error)
}

type ModelAuthorizer struct {
	Policies PolicyLister
	Runs     RunLister
	Now      func() time.Time
}

func (authorizer ModelAuthorizer) AuthorizeTaskModel(ctx context.Context, principal iam.Principal, workspaceID, gatewayID, model string) error {
	if authorizer.Policies == nil || strings.TrimSpace(workspaceID) == "" {
		return ErrUnavailable
	}
	policies, err := authorizer.Policies.ListModelPolicies(ctx, principal, workspaceID)
	if err != nil {
		return ErrUnavailable
	}
	key := strings.TrimSpace(gatewayID) + ":" + strings.TrimSpace(model)
	var selected *modelpolicy.ModelPolicy
	for index := range policies {
		if policies[index].ModelKey == key {
			selected = &policies[index]
			break
		}
	}
	if selected == nil {
		return nil
	}
	if !selected.Enabled {
		return ErrDisabled
	}
	if selected.MonthlyTokenLimit == 0 && selected.MonthlyCostLimitUSD == 0 {
		return nil
	}
	if authorizer.Runs == nil {
		return ErrUnavailable
	}
	runs, err := authorizer.Runs.ListObservabilityRuns(ctx, workspaceID)
	if err != nil {
		return ErrUnavailable
	}
	now := time.Now
	if authorizer.Now != nil {
		now = authorizer.Now
	}
	month := now().UTC()
	var tokens uint64
	var cost float64
	for _, run := range runs {
		if run.ModelID != model || run.StartedAt.Year() != month.Year() || run.StartedAt.Month() != month.Month() {
			continue
		}
		if run.InputTokens > 0 {
			tokens += uint64(run.InputTokens)
		}
		if run.OutputTokens > 0 {
			tokens += uint64(run.OutputTokens)
		}
		cost += run.EstimatedCostUSD
	}
	if selected.MonthlyTokenLimit > 0 && tokens >= selected.MonthlyTokenLimit {
		return ErrTokenExhausted
	}
	if selected.MonthlyCostLimitUSD > 0 && cost >= selected.MonthlyCostLimitUSD {
		return ErrCostExhausted
	}
	return nil
}
