package agentconversation

import (
	"encoding/json"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"time"
)

// cloneLeaseExpiry 消费控制面冻结的总预算，不依赖开发环境进程的默认配置。
func cloneLeaseExpiry(fields map[string]json.RawMessage) (time.Time, error) {
	var total string
	if raw := fields["BudgetTotal"]; len(raw) != 0 {
		if err := json.Unmarshal(raw, &total); err != nil {
			return time.Time{}, ErrInvalid
		}
	}
	budget, err := clonebudget.ParseBudget(total)
	if err != nil {
		return time.Time{}, ErrInvalid
	}
	return time.Now().UTC().Add(budget.JobTimeout() + 10*time.Second), nil
}
