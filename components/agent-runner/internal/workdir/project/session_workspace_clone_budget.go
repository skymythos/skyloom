package project

import (
	"net/http"
	"time"

	repositoryclonev1 "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

// cloneRequestTimeout 优先使用控制面冻结的总预算，避免 Runtime 与后台任务的运维配置漂移。
func (handler *sessionWorkspaceHandler) cloneRequestTimeout(request *http.Request) (time.Duration, error) {
	budget, err := repositoryclonev1.LoadBudget()
	if total := request.Header.Get(repositoryclonev1.TimeoutHeader); total != "" {
		budget, err = repositoryclonev1.ParseBudget(total)
	}
	if err != nil {
		return 0, err
	}
	if handler.cloneTimeout > 0 {
		budget.Total = handler.cloneTimeout
	}
	return budget.Total, nil
}
