package knowledgesync

import (
	"context"
	"os"
	"time"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// ConfigureQualityContext wires knowledge quality metrics and participation lookup into parent's lifecycle.
func ConfigureQualityContext(parent context.Context, service *knowledge.Service, manager *remotetask.Manager) (func(), error) {
	ctx, cancel := context.WithCancel(parent)
	runtime := knowledge.QualityRuntime{Task: func(ctx context.Context, workspace, task string) (knowledge.QualityTask, error) {
		v, err := manager.KnowledgeParticipation(ctx, workspace, task)
		return knowledge.QualityTask{RunID: v.RunID, FlowID: v.FlowID, FlowVersion: v.FlowVersion, OwnerID: v.OwnerID, WorkNodes: v.WorkNodes}, err
	}}
	config := q.ConfigFromEnvironment(os.LookupEnv)
	config.ServiceName = "fusion-control-plane"
	var exporter *q.Exporter
	if config.Enabled {
		var err error
		exporter, err = q.New(ctx, config)
		if err != nil {
			cancel()
			return nil, err
		}
		runtime.Sink = exporter
	}
	backend := observability.BackendConfigFromEnvironment(os.LookupEnv)
	if backend.Endpoint != "" && (backend.Kind == "greptimedb" || backend.Kind == "greptime") {
		reader, err := observability.NewKnowledgeQualityBackend(backend)
		if err != nil {
			cancel()
			return nil, err
		}
		runtime.Reader = reader
	}
	service.ConfigureQuality(runtime)
	done := make(chan struct{})
	go safego.Run("knowledgesync.qualityWorker", func() { defer close(done); service.QualityWorker(ctx) })
	return func() {
		cancel()
		<-done
		if exporter == nil {
			return
		}
		shutdownCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
		defer stop()
		_ = exporter.Shutdown(shutdownCtx)
	}, nil
}
