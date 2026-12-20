package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type telemetryExecutor func(context.Context, native.RunRequest, func(native.Event) error) error

type telemetryMemberReader struct{ state managedrole.State }

func (r telemetryMemberReader) Get(context.Context, managedrole.GetRequest) (managedrole.Execution, error) {
	return managedrole.Execution{State: r.state}, nil
}

func (run telemetryExecutor) Run(ctx context.Context, request native.RunRequest, emit func(native.Event) error) error {
	return run(ctx, request, emit)
}
func (telemetryExecutor) Permission(context.Context, native.PermissionResponse) error { return nil }

func telemetryFixture(t *testing.T, run telemetryExecutor, recorder observability.Recorder) (*Server, native.RunRequest) {
	t.Helper()
	store := openTest(t)
	server, err := NewServer(t.Context(), store, 1, run, ServerOptions{Telemetry: recorder})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	accepted, fresh, err := store.Accept(t.Context(), fixture("telemetry-"+strings.ReplaceAll(t.Name(), "/", "-")), "telemetry-key")
	if err != nil || !fresh {
		t.Fatalf("accept = %v, fresh=%v", err, fresh)
	}
	request := native.RunRequest{WorkspaceID: accepted.Conversation.WorkspaceID,
		ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, RuntimeID: "codex",
		Model: native.Model{ProviderID: "provider", ModelID: "model", APIKey: "secret-api-key"}, TimeoutSeconds: 10}
	return server, request
}

func runTelemetryFixture(t *testing.T, server *Server, request native.RunRequest) {
	t.Helper()
	server.wg.Add(1)
	server.runContext(t.Context(), request)
}

func spanAttributes(values []attribute.KeyValue) map[string]string {
	result := map[string]string{}
	for _, value := range values {
		result[string(value.Key)] = value.Value.String()
	}
	return result
}

func TestConversationExecutionExportsPersistedMetadataWithoutBodies(t *testing.T) {
	t.Parallel()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	meter := sdkmetric.NewMeterProvider()
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
		if err := meter.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	recorder, err := observability.NewRecorder(provider.Tracer("test"), meter.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	cost := 0.02
	run := telemetryExecutor(func(_ context.Context, _ native.RunRequest, emit func(native.Event) error) error {
		events := []native.Event{
			{Sequence: 1, Kind: "tool", ToolID: "tool-1", Status: "in_progress", Text: "secret-body"},
			{Sequence: 2, Kind: "tool", ToolID: "tool-1", Status: "completed", Text: "secret-body"},
			{Sequence: 3, Kind: "usage", UsageScope: "model_call", InputTokens: 12, OutputTokens: 5,
				ReasoningTokens: 2, ReasoningIncludedInOutput: true, CacheReadTokens: 3, CacheWriteTokens: 1,
				ReportedCostUSD: &cost, Text: "secret-body", ContextUsage: &native.ContextUsage{UsedTokens: 21, CapacityTokens: 100}},
			{Sequence: 4, Kind: "completed", Text: "secret-body"},
		}
		for _, event := range events {
			if err := emit(event); err != nil {
				return err
			}
			if event.Sequence == 3 {
				if err := emit(event); err != nil {
					return err
				}
			}
		}
		return nil
	})
	server, request := telemetryFixture(t, run, recorder)
	runTelemetryFixture(t, server, request)
	spans := exporter.GetSpans()
	byName := map[string][]tracetest.SpanStub{}
	for _, span := range spans {
		byName[span.Name] = append(byName[span.Name], span)
		for key, value := range spanAttributes(span.Attributes) {
			if strings.Contains(key+value, "secret-body") || strings.Contains(key+value, "secret-api-key") {
				t.Fatalf("secret leaked in %s: %s=%s", span.Name, key, value)
			}
		}
	}
	for name, count := range map[string]int{"task.run": 1, "agent.session": 1, "agent.turn": 1, "tool.call": 1, "llm.call": 1} {
		if len(byName[name]) != count {
			t.Fatalf("%s count=%d, want %d", name, len(byName[name]), count)
		}
	}
	root := byName["task.run"][0]
	session := byName["agent.session"][0]
	turn := byName["agent.turn"][0]
	if session.Parent.SpanID() != root.SpanContext.SpanID() || turn.Parent.SpanID() != session.SpanContext.SpanID() {
		t.Fatal("broken task/session/turn parent chain")
	}
	if byName["llm.call"][0].Parent.SpanID() != turn.SpanContext.SpanID() || byName["tool.call"][0].Parent.SpanID() != turn.SpanContext.SpanID() {
		t.Fatal("model or tool call is not under turn")
	}
	rootAttrs := spanAttributes(root.Attributes)
	if rootAttrs["fusion.task.id"] != request.TurnID || rootAttrs["fusion.workspace.id"] != request.WorkspaceID ||
		rootAttrs["fusion.task.status"] != "completed" ||
		rootAttrs["fusion.observability.run.id"] != api.ObservabilityRunID(request.WorkspaceID, request.TurnID) ||
		rootAttrs["fusion.workload.kind"] != "development_machine" || rootAttrs["fusion.workload.id"] != request.ConversationID {
		t.Fatalf("root correlation = %#v", rootAttrs)
	}
	usage := spanAttributes(byName["llm.call"][0].Attributes)
	if usage["fusion.gen_ai.call_id"] != request.TurnID+"/3" || usage["gen_ai.usage.input_tokens"] != "12" ||
		usage["gen_ai.usage.output_tokens"] != "5" || usage["fusion.gen_ai.usage.reasoning_tokens"] != "2" ||
		usage["fusion.gen_ai.usage.cache_read_tokens"] != "3" || usage["fusion.gen_ai.cost.total_usd"] != "0.02" ||
		usage["fusion.context.used_tokens"] != "21" {
		t.Fatalf("model usage = %#v", usage)
	}
}

func TestConversationExecutionFailureAndDisabledRecorder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		run  telemetryExecutor
	}{
		{"executor-error", func(context.Context, native.RunRequest, func(native.Event) error) error {
			return errors.New("executor failed")
		}},
		{"native-failure", func(_ context.Context, _ native.RunRequest, emit func(native.Event) error) error {
			return emit(native.Event{Sequence: 1, Kind: "failed", ErrorCode: "model_error", Text: "secret-body"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exporter := tracetest.NewInMemoryExporter()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
			meter := sdkmetric.NewMeterProvider()
			t.Cleanup(func() {
				if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
					t.Error(err)
				}
				if err := meter.Shutdown(context.WithoutCancel(t.Context())); err != nil {
					t.Error(err)
				}
			})
			recorder, err := observability.NewRecorder(provider.Tracer("test"), meter.Meter("test"))
			if err != nil {
				t.Fatal(err)
			}
			server, request := telemetryFixture(t, tc.run, recorder)
			runTelemetryFixture(t, server, request)
			var root *tracetest.SpanStub
			for _, span := range exporter.GetSpans() {
				if span.Name == "task.run" {
					root = &span
				}
			}
			if root == nil || spanAttributes(root.Attributes)["fusion.task.status"] != "failed" {
				t.Fatalf("failed run missing failed root: %#v", root)
			}
		})
	}
	server, request := telemetryFixture(t, func(_ context.Context, _ native.RunRequest, emit func(native.Event) error) error {
		return emit(native.Event{Sequence: 1, Kind: "completed"})
	}, nil)
	runTelemetryFixture(t, server, request)
	turn, err := server.store.telemetryTurn(t.Context(), request)
	if err != nil || turn.Status != "succeeded" {
		t.Fatalf("execution without recorder = %s, %v", turn.Status, err)
	}
}

func TestConversationCancellationClosesActiveToolAndTask(t *testing.T) {
	t.Parallel()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	meter := sdkmetric.NewMeterProvider()
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
		if err := meter.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	recorder, err := observability.NewRecorder(provider.Tracer("test"), meter.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	var store *Store
	run := telemetryExecutor(func(ctx context.Context, request native.RunRequest, emit func(native.Event) error) error {
		if err := emit(native.Event{Sequence: 1, Kind: "tool", ToolID: "pending-tool", Status: "in_progress"}); err != nil {
			return err
		}
		turn, err := store.telemetryTurn(ctx, request)
		if err != nil {
			return err
		}
		_, _, err = store.Cancel(ctx, request.WorkspaceID, request.ConversationID, request.TurnID, turn.Revision)
		if err != nil {
			return err
		}
		// 固定取消请求时间，确保它严格早于执行退出回执。
		_, err = store.db.ExecContext(ctx, `UPDATE turns SET document=json_set(document,'$.completedAt',?) WHERE id=?`,
			time.Unix(1, 0).UTC().Format(time.RFC3339Nano), request.TurnID)
		return err
	})
	server, request := telemetryFixture(t, run, recorder)
	store = server.store
	runTelemetryFixture(t, server, request)
	turn, err := store.telemetryTurn(t.Context(), request)
	if err != nil || turn.Status != "canceled" {
		t.Fatalf("canceled turn = %s, %v", turn.Status, err)
	}
	if turn.CompletedAt == nil || turn.StoppedAt == nil || !turn.CompletedAt.Before(*turn.StoppedAt) {
		t.Fatalf("cancel and stop timing = %v / %v", turn.CompletedAt, turn.StoppedAt)
	}
	counts := map[string]int{}
	for _, span := range exporter.GetSpans() {
		counts[span.Name]++
		if span.Name == "task.run" || span.Name == "agent.session" || span.Name == "agent.turn" || span.Name == "tool.call" {
			if !span.EndTime.Equal(*turn.StoppedAt) {
				t.Fatalf("%s ended %s; stopped %s", span.Name, span.EndTime, turn.StoppedAt)
			}
		}
		if span.Name == "task.run" && spanAttributes(span.Attributes)["fusion.task.status"] != "canceled" {
			t.Fatalf("task status = %#v", spanAttributes(span.Attributes))
		}
	}
	if counts["task.run"] != 1 || counts["agent.turn"] != 1 || counts["tool.call"] != 1 {
		t.Fatalf("incomplete canceled span tree: %#v", counts)
	}
}

func TestConversationTimeoutUsesPersistedFailure(t *testing.T) {
	t.Parallel()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	meter := sdkmetric.NewMeterProvider()
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
		if err := meter.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	recorder, err := observability.NewRecorder(provider.Tracer("test"), meter.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	server, request := telemetryFixture(t, func(ctx context.Context, _ native.RunRequest, _ func(native.Event) error) error {
		<-ctx.Done()
		return ctx.Err()
	}, recorder)
	request.TimeoutSeconds = 1
	runTelemetryFixture(t, server, request)
	turn, err := server.store.telemetryTurn(t.Context(), request)
	if err != nil || turn.Status != "failed" || turn.FailureCode != "agent_execution_timeout" {
		t.Fatalf("timeout turn = %s/%s, %v", turn.Status, turn.FailureCode, err)
	}
	for _, span := range exporter.GetSpans() {
		if span.Name == "task.run" {
			if spanAttributes(span.Attributes)["fusion.task.status"] != "failed" {
				t.Fatalf("timeout task status = %#v", spanAttributes(span.Attributes))
			}
			return
		}
	}
	t.Fatal("timeout root span missing")
}

func TestMemberReconcileExportsPersistedNativeTraceOnce(t *testing.T) {
	t.Parallel()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	meter := sdkmetric.NewMeterProvider()
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
		if err := meter.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	recorder, err := observability.NewRecorder(provider.Tracer("member-test"), meter.Meter("member-test"))
	if err != nil {
		t.Fatal(err)
	}
	store := openTest(t)
	server, err := NewServer(t.Context(), store, 1, telemetryExecutor(func(context.Context, native.RunRequest, func(native.Event) error) error { return nil }), ServerOptions{Telemetry: recorder})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	memberTurn := prepareTelemetryMember(t, store)
	for _, event := range []native.Event{
		{Sequence: 1, Kind: "session", Status: "running", NativeSessionID: "native-secret", Text: "private-body"},
		{Sequence: 2, Kind: "thought", Text: "private-body"},
		{Sequence: 3, Kind: "tool", ToolID: "member-tool", Status: "in_progress", Text: "private-body"},
		{Sequence: 4, Kind: "tool", ToolID: "member-tool", Status: "completed", Text: "private-body"},
	} {
		if err := store.AppendMemberProgress(t.Context(), "workspace", "member-telemetry", memberTurn, "member-one", event); err != nil {
			t.Fatal(err)
		}
	}
	for sequence := uint64(5); sequence < 135; sequence++ {
		event := native.Event{Sequence: sequence, Kind: "usage", UsageScope: "model_call",
			InputTokens: 8, OutputTokens: 3, ReasoningTokens: 2,
			ReasoningIncludedInOutput: sequence%2 == 0, Text: "private-body"}
		if sequence == 5 {
			event.ContextUsage = &native.ContextUsage{UsedTokens: 30, CapacityTokens: 100}
		}
		if err := store.AppendMemberProgress(t.Context(), "workspace", "member-telemetry", memberTurn, "member-one", event); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.reconcileMembers(t.Context(), &completedMember{}, server.observeMemberReconciled); err != nil {
		t.Fatal(err)
	}
	server.observeMemberReconciled(t.Context(), "workspace", "member-telemetry", memberTurn)
	if err := store.reconcileMembers(t.Context(), &completedMember{}, server.observeMemberReconciled); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, span := range exporter.GetSpans() {
		counts[span.Name]++
		attrs := spanAttributes(span.Attributes)
		for key, value := range attrs {
			if strings.Contains(key+value, "private-body") {
				t.Fatal("member body leaked into trace")
			}
		}
		if span.Name == "task.run" && (attrs["fusion.task.status"] != "completed" || attrs["fusion.task.id"] != memberTurn) {
			t.Fatalf("member task attrs = %#v", attrs)
		}
		if span.Name == "llm.call" && (attrs["fusion.gen_ai.call_id"] == memberTurn+"/5" || attrs["fusion.gen_ai.call_id"] == memberTurn+"/6") {
			want := "5"
			if attrs["fusion.gen_ai.call_id"] == memberTurn+"/6" {
				want = "3"
			}
			if attrs["gen_ai.usage.output_tokens"] != want {
				t.Fatalf("reasoning inclusion attr = %#v", attrs)
			}
			if want == "5" && attrs["fusion.context.used_tokens"] != "30" {
				t.Fatalf("context attr = %#v", attrs)
			}
		}
	}
	for name, count := range map[string]int{"task.run": 1, "agent.session": 1, "agent.turn": 1, "tool.call": 1, "llm.call": 130} {
		if counts[name] != count {
			t.Fatalf("member %s count = %d, want %d", name, counts[name], count)
		}
	}
}

func prepareTelemetryMember(t *testing.T, store *Store) string {
	t.Helper()
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "member-telemetry", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "member", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": conversation.ID, "actorUserId": "owner"})
	}
	recommendation := map[string]any{"id": "member-rec", "workspaceId": "workspace", "conversationId": conversation.ID, "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "member-key"}
	if _, err := store.Collaboration(t.Context(), "workspace", conversation.ID, "members.recommend", api.Collaboration{Key: "member-key", Value: encode(recommendation), Event: event("member-recommended")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "member-one", "workspaceId": "workspace", "conversationId": conversation.ID, "userId": "owner", "recommendationId": "member-rec", "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.0"}, "executionBinding": map[string]string{"runtimeId": "codex"}}
	if _, err := store.Collaboration(t.Context(), "workspace", conversation.ID, "members.decide", api.Collaboration{ID: "member-rec", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("member-confirmed")}); err != nil {
		t.Fatal(err)
	}
	dispatch := api.DirectDispatch{SessionID: "member-one", AgentAssetID: "agent-a", ReleaseVersion: "1.0", DisplayName: "member", Instruction: "private-body", MessageID: "member-message", TurnID: "member-turn", RequestSHA256: strings.Repeat("a", 64)}
	if _, err := store.DirectDispatch(t.Context(), "workspace", conversation.ID, "member-dispatch", dispatch); err != nil {
		t.Fatal(err)
	}
	member["status"], member["revision"] = "working", 2
	member["executionId"], member["lastInvocationId"] = "member-execution", "member-invocation"
	member["_invocationTurnId"] = dispatch.TurnID
	if _, err := store.Collaboration(t.Context(), "workspace", conversation.ID, "members.update", api.Collaboration{ID: "member-one", Revision: 1, Value: encode(member), Event: event("member-working")}); err != nil {
		t.Fatal(err)
	}
	return dispatch.TurnID
}

func TestMemberInputRequiredDoesNotCloseTrace(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	turnID := prepareTelemetryMember(t, store)
	callbacks := 0
	err := store.reconcileMembers(t.Context(), telemetryMemberReader{state: managedrole.StateInputRequired},
		func(context.Context, string, string, string) { callbacks++ })
	if err != nil || callbacks != 0 {
		t.Fatalf("input-required callbacks=%d, err=%v", callbacks, err)
	}
	turn, err := store.telemetryTurn(t.Context(), native.RunRequest{WorkspaceID: "workspace", ConversationID: "member-telemetry", TurnID: turnID})
	if err != nil || turn.Status != "running" {
		t.Fatalf("input-required turn = %s, %v", turn.Status, err)
	}
}

// completed持久化与executor清理返回之间允许软删，但内部遥测收尾仍须结束全部span。
func TestConversationTelemetryClosesAfterImmediateSourceDeletion(t *testing.T) {
	t.Parallel()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	meter := sdkmetric.NewMeterProvider()
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
		if err := meter.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	recorder, err := observability.NewRecorder(provider.Tracer("test"), meter.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	var store *Store
	run := telemetryExecutor(func(ctx context.Context, req native.RunRequest, emit func(native.Event) error) error {
		if err := emit(native.Event{Sequence: 1, Kind: "completed"}); err != nil {
			return err
		}
		return store.Delete(ctx, req.WorkspaceID, req.ConversationID)
	})
	server, request := telemetryFixture(t, run, recorder)
	store = server.store
	runTelemetryFixture(t, server, request)
	counts := map[string]int{}
	for _, span := range exporter.GetSpans() {
		counts[span.Name]++
	}
	for _, name := range []string{"task.run", "agent.session", "agent.turn"} {
		if counts[name] != 1 {
			t.Fatalf("deleted source left %s open: %v", name, counts)
		}
	}
	if _, err = store.Locate(t.Context(), request.ConversationID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ordinary lookup exposes deleted source: %v", err)
	}
}
