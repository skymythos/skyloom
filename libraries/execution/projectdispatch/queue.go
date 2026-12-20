package projectdispatch

import (
	"math"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func projectKey(o api.ProjectDispatchOperation) string {
	return Hash([]string{o.OrganizationID, o.UserID, o.WorkspaceID, o.ProjectID})
}

func score(record api.ProjectDispatchRecord, now time.Time) int {
	age := 0
	if !record.AvailableAt.IsZero() && now.After(record.AvailableAt) {
		age = int(math.Min(1000000, math.Floor(now.Sub(record.AvailableAt).Seconds())))
	}
	return min(1000000, record.Operation.Priority+age)
}

// ClaimLess 先轮转项目，再按优先级和等待老化选取工作，避免低优先级永久饥饿。
func ClaimLess(a, b api.ProjectDispatchRecord, served map[string]time.Time, now time.Time) bool {
	aServed, bServed := served[projectKey(a.Operation)], served[projectKey(b.Operation)]
	if !aServed.Equal(bServed) {
		return aServed.Before(bServed)
	}
	aScore, bScore := score(a, now), score(b, now)
	if aScore != bScore {
		return aScore > bScore
	}
	if !a.AvailableAt.Equal(b.AvailableAt) {
		return a.AvailableAt.Before(b.AvailableAt)
	}
	return a.Operation.ID < b.Operation.ID
}
