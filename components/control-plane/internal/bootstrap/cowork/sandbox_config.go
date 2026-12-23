package cowork

import (
	"errors"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/managedworker"
)

// ConfigureSandboxes 装配编排 Run 的 Managed E2B 执行器；agent-sandbox 回退路径已下线。
func ConfigureSandboxes(service *agentsservice.Service, worker *managedworker.Worker) error {
	if worker == nil {
		return errors.New("automations require the Managed E2B runtime")
	}
	service.Workers = worker
	if service.Store != nil {
		service.Workers = worker.WithLegacyRunLookup(service.Store.GetRun)
	}
	return nil
}
