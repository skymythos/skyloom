package agentconversation

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCloneReceiptLeaseCoversControlPlaneBudget(t *testing.T) {
	t.Parallel()
	expires, err := cloneLeaseExpiry(map[string]json.RawMessage{"BudgetTotal": json.RawMessage(`"45m"`)})
	if err != nil || time.Until(expires) < 46*time.Minute {
		t.Fatalf("lease expires before configured clone: %v %v", expires, err)
	}
	if _, err := cloneLeaseExpiry(map[string]json.RawMessage{"BudgetTotal": json.RawMessage(`"invalid"`)}); err == nil {
		t.Fatal("invalid budget accepted")
	}
}
