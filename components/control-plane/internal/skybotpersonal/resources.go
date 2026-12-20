package skybotpersonal

import (
	"context"
	"math"
	"regexp"
	"slices"
	"time"

	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
	"github.com/jackc/pgx/v5"
)

var decimalBalance = regexp.MustCompile(`^-?[0-9]{1,15}(\.[0-9]{1,18})?$`)

func snapshotConnected(models []Model, resources []resource.Resource, legacyConnected bool) bool {
	if len(models) > 0 || len(resources) == 0 && legacyConnected {
		return true
	}
	for _, item := range resources {
		if item.ID == "chatgpt-subscription" && item.State == "connected" {
			return true
		}
	}
	return false
}

func normalizeResources(input []resource.Resource) []resource.Resource {
	result := make([]resource.Resource, 0, 7)
	seen := map[string]bool{}
	for _, value := range input[:min(len(input), 32)] {
		if !validResource(value) || seen[value.ID] {
			continue
		}
		seen[value.ID] = true
		value.Usage = normalizeUsage(value.Provider, value.Usage, time.Now())
		result = append(result, value)
	}
	return result
}

func validResource(value resource.Resource) bool {
	if !slices.Contains([]string{"configured", "connected", "authorization_required", "runtime_unavailable"}, value.State) {
		return false
	}
	if value.Provider == "chatgpt" {
		return value.ID == "chatgpt-subscription" && value.AuthMode == "subscription"
	}
	return slices.Contains([]string{"claude", "qwen", "deepseek"}, value.Provider) &&
		slices.Contains([]string{"subscription", "api-key"}, value.AuthMode) && value.ID == value.Provider+"-"+value.AuthMode
}

func normalizeUsage(provider string, input resource.Usage, now time.Time) resource.Usage {
	if !slices.Contains([]string{"available", "unsupported", "unknown", "error"}, input.State) {
		return resource.Usage{State: "unknown"}
	}
	if input.State == "unsupported" || input.State == "unknown" {
		return resource.Usage{State: input.State}
	}
	output, valid := normalizeUsageContent(provider, input, now)
	if !valid {
		return resource.Usage{State: "unknown"}
	}
	output.UpdatedAt = usageTimestamp(input.UpdatedAt, now)
	if output.State == "available" && !usageHasData(output) {
		output.State = "unknown"
	}
	return output
}

func normalizeUsageContent(provider string, input resource.Usage, now time.Time) (resource.Usage, bool) {
	output := resource.Usage{State: input.State, Source: input.Source}
	if provider == "claude" && input.Source == "claude-code" {
		output.Windows = normalizeWindows(input.Windows, now)
	} else if provider == "deepseek" && input.Source == "deepseek-api" {
		output.Balances = normalizeBalances(input.Balances)
	} else {
		return resource.Usage{}, false
	}
	return output, true
}

func usageTimestamp(value *time.Time, now time.Time) *time.Time {
	if value == nil || value.IsZero() || value.After(now.Add(time.Minute)) {
		return nil
	}
	updated := value.UTC()
	return &updated
}

func usageHasData(value resource.Usage) bool {
	return value.UpdatedAt != nil && len(value.Windows)+len(value.Balances) > 0
}

func normalizeWindows(input []resource.Window, now time.Time) []resource.Window {
	var result []resource.Window
	seen := map[string]bool{}
	for _, window := range input[:min(len(input), 8)] {
		if seen[window.ID] || !slices.Contains([]string{"five_hour", "seven_day", "seven_day_opus", "seven_day_sonnet"}, window.ID) {
			continue
		}
		if math.IsNaN(window.UsedPercentage) || math.IsInf(window.UsedPercentage, 0) || window.UsedPercentage < 0 || window.UsedPercentage > 100 {
			continue
		}
		if window.ResetsAt.IsZero() || window.ResetsAt.After(now.Add(35*24*time.Hour)) {
			continue
		}
		seen[window.ID] = true
		result = append(result, window)
	}
	return result
}

func normalizeBalances(input []resource.Balance) []resource.Balance {
	var result []resource.Balance
	seen := map[string]bool{}
	for _, balance := range input[:min(len(input), 4)] {
		if seen[balance.Currency] || !slices.Contains([]string{"CNY", "USD"}, balance.Currency) || !decimalBalance.MatchString(balance.Total) {
			continue
		}
		seen[balance.Currency] = true
		result = append(result, balance)
	}
	return result
}

func snapshotModels(input []Model, resources []resource.Resource) []Model {
	available := map[string]bool{}
	for _, value := range resources {
		available[value.ID] = value.State == "connected" || value.State == "configured"
	}
	result := make([]Model, 0, len(input))
	for _, model := range normalizeModels(input) {
		if _, native := resource.NativeRuntime(model.ID); !native || available[model.ResourceID] {
			result = append(result, model)
		}
	}
	return result
}

func updateConnectionProjection(ctx context.Context, tx pgx.Tx, state deviceState, result Completion) error {
	if result.OK {
		return updateProjection(ctx, tx, state, result)
	}
	_, err := tx.Exec(ctx, `UPDATE skybot_personal_runners SET public_error=$3 WHERE owner_id=$1 AND device_id=$2`, state.owner, state.id, result.Error)
	return err
}

// updateResourceUsage 只更新已经由连接快照登记的资源；推理回执不能扩大模型目录。
func updateResourceUsage(ctx context.Context, tx pgx.Tx, state deviceState, input []resource.Resource) error {
	if len(input) == 0 {
		return nil
	}
	var current []resource.Resource
	if err := tx.QueryRow(ctx, `SELECT resources FROM skybot_personal_runners WHERE owner_id=$1 AND device_id=$2`, state.owner, state.id).Scan(&current); err != nil {
		return err
	}
	for _, incoming := range input {
		for i := range current {
			if current[i].ID == incoming.ID {
				current[i] = incoming
			}
		}
	}
	_, err := tx.Exec(ctx, `UPDATE skybot_personal_runners SET resources=$3::jsonb WHERE owner_id=$1 AND device_id=$2`, state.owner, state.id, current)
	return err
}
