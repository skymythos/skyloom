package workspaceagent_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// This opt-in test sends only synthetic IDs and token counts. It drives the
// native Worker path, flushes OTLP through Collector, then reads the canary
// through the same GreptimeDB backend used by the Console.
func TestDevelopmentTurnPersistsThroughCollectorAndGreptime(t *testing.T) {
	greptimeEndpoint := os.Getenv("FUSION_TEST_GREPTIME_ENDPOINT")
	collectorEndpoint := os.Getenv("FUSION_TEST_OTLP_ENDPOINT")
	if greptimeEndpoint == "" || collectorEndpoint == "" {
		t.Skip("set FUSION_TEST_GREPTIME_ENDPOINT and FUSION_TEST_OTLP_ENDPOINT")
	}
	unique := fmt.Sprintf("development-canary-%d", time.Now().UnixNano())
	workspaceID, userID := unique+"-workspace", unique+"-user"
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collectorEndpoint)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	t.Setenv("OTEL_TRACES_EXPORTER", "otlp")
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	t.Setenv("OTEL_LOGS_EXPORTER", "none")
	otelRuntime, err := observability.NewOTelRuntime(t.Context(), observability.OTelConfig{Enabled: true, ServiceName: "fusion-control-plane"})
	if err != nil {
		t.Fatal(err)
	}
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	native := &nativeSessionFixture{run: func(_ context.Context, _ iam.Principal, _ agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		return emit(agentbotv1.Event{Sequence: 1, Kind: "completed", InputTokens: 13, OutputTokens: 8})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{RequireAgentSessions: true, AgentSessions: native, Repository: repository, Runtime: &workerRuntime{}, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, ObservabilityRuns: runs, Telemetry: otelRuntime.Recorder, WorkerID: unique, LeaseTTL: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: workspaceID, UserID: userID, ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "synthetic canary", IdempotencyKey: unique, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("ProcessOne() = %v, %v", processed, processErr)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := otelRuntime.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	backend, err := observability.NewBackend(observability.BackendConfig{Kind: "greptimedb", Endpoint: greptimeEndpoint, Database: "public"})
	if err != nil {
		t.Fatal(err)
	}
	var lastReport any
	var lastErr error
	testChatPollUntil(t, 15*time.Second, 250*time.Millisecond, func() bool {
		report, queryErr := backend.QueryTask(t.Context(), observability.TaskQuery{WorkspaceID: workspaceID, TaskID: accepted.Turn.ID})
		lastReport, lastErr = report, queryErr
		turnFound, usageFound := false, false
		for _, span := range report.Trace.Spans {
			turnFound = turnFound || span.Name == "agent.turn"
			usageFound = usageFound || (span.Name == "llm.call" && span.Tokens.Input == 13 && span.Tokens.Output == 8)
		}
		if queryErr == nil && report.Overview.TraceID != "" && turnFound && usageFound && report.Overview.AgentTurns == 1 && report.Overview.LLMCalls == 1 && report.Overview.Tokens.Input == 13 && report.Overview.Tokens.Output == 8 {
			t.Logf("persisted synthetic development telemetry workspace=%s turn=%s trace=%s", workspaceID, accepted.Turn.ID, report.Overview.TraceID)
			return true
		}
		return false
	}, func() {
		t.Fatalf("development telemetry was not queryable before deadline: report=%+v err=%v", lastReport, lastErr)
	})
}
