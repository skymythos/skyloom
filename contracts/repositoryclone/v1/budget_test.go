package repositoryclonev1

import (
	"testing"
	"time"
)

func TestBudgetConfigurationKeepsOuterDeadlinesLonger(t *testing.T) {
	t.Setenv(TimeoutEnvironment, "45m")
	// 已移除的静默配置不能重新启用日志活动检测或阻止合法总预算。
	t.Setenv("FUSION_GIT_CLONE_IDLE_TIMEOUT", "invalid")
	budget, err := LoadBudget()
	if err != nil || budget.Total != 45*time.Minute {
		t.Fatalf("budget=%+v err=%v", budget, err)
	}
	if budget.RequestTimeout() != 45*time.Minute+30*time.Second || budget.JobTimeout() != 46*time.Minute {
		t.Fatalf("outer timeouts do not cover configured clone: %+v", budget)
	}
}

func TestBudgetDefaultsToFifteenMinutes(t *testing.T) {
	budget, err := ParseBudget("")
	if err != nil || budget.Total != 15*time.Minute {
		t.Fatalf("budget=%+v err=%v", budget, err)
	}
}

func TestBudgetRejectsInvalidConfiguration(t *testing.T) {
	for _, value := range []string{"0", "-1s", "invalid", "25h"} {
		if _, err := ParseBudget(value); err == nil {
			t.Fatalf("accepted total=%q", value)
		}
	}
}
