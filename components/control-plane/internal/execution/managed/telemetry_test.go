package managed_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type recordingObs struct {
	mu       sync.Mutex
	started  []managed.ObservabilityStart
	traces   []string
	progress []managed.ObservabilityProgress
	fin      []managed.ObservabilityFinish
}

func (r *recordingObs) EnsureRun(_ context.Context, req managed.ObservabilityStart) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = append(r.started, req)
	return nil
}

func (r *recordingObs) UpdateTrace(_ context.Context, _, _, traceID string, _ bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.traces = append(r.traces, traceID)
	return nil
}

func (r *recordingObs) RecordProgress(_ context.Context, req managed.ObservabilityProgress) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.progress = append(r.progress, req)
	return nil
}

func (r *recordingObs) FinishRun(_ context.Context, req managed.ObservabilityFinish) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fin = append(r.fin, req)
	return nil
}

func TestOrchestratorObservabilityRecordsUsageAndLinksParkResumeSpans(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-obs", TemplateID: "tpl"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-obs", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(srv.URL, "http://"),
		},
	})
	spanRecorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder))
	obs := &recordingObs{}

	var parkOnce sync.Once
	var orch *managed.Orchestrator
	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:          pool,
		Store:         managed.NewMemoryStore(),
		Blobs:         transcriptstore.NewMemoryBlobSink(),
		Observability: obs,
		Tracer:        tp.Tracer("managed-test"),
		NodeExecutor: func(ctx context.Context, rec managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			park := false
			parkOnce.Do(func() {
				park = true
				_, _ = orch.ParkForChildTask(ctx, rec, node.ID, 1, "idem-obs", "child-obs", map[string]dagengine.State{"step-1": dagengine.Pending})
			})
			if park {
				return managed.NodeResult{NodeID: node.ID, State: string(managed.StateWaiting)}, nil
			}
			return managed.NodeResult{
				NodeID: node.ID, State: string(managed.StateCompleted),
				Usage: managed.ModelUsage{InputTokens: 300, OutputTokens: 120},
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-obs", Domain: managed.DomainTask, ClusterID: "e2b-obs",
		Nodes: []managed.NodeSpec{{ID: "step-1", RuntimeID: "codex", Model: managed.ModelSpec{ModelID: "gpt-5"}}},
	})
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("first ProcessOne: %v", err)
	}
	if _, _, err := orch.WakeChildTask(t.Context(), "child-obs", managed.InvocationCompleted, []byte(`{}`)); err != nil {
		t.Fatalf("WakeChildTask: %v", err)
	}
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("resumed ProcessOne: %v", err)
	}

	ended := filterEndedSpans(spanRecorder.Ended(), "managed.run")
	if len(ended) != 2 || len(ended[1].Links()) != 1 || ended[1].Links()[0].SpanContext.SpanID() != ended[0].SpanContext().SpanID() {
		t.Fatalf("expected SpanLink from resumed span[1] to parked span[0], got runSpans=%d all=%d", len(ended), len(spanRecorder.Ended()))
	}
	obs.mu.Lock()
	defer obs.mu.Unlock()
	if len(obs.started) != 2 || len(obs.progress) != 1 || len(obs.fin) != 1 || obs.fin[0].InputTokens != 300 || obs.fin[0].OutputTokens != 120 || obs.fin[0].Status != "completed" {
		t.Fatalf("unexpected observability records started=%#v progress=%#v fin=%#v", obs.started, obs.progress, obs.fin)
	}
}

func TestOrchestratorObservabilitySubSpansAndMetrics(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			_ = json.NewEncoder(w).Encode(e2bclient.Sandbox{SandboxID: "sbx-subspan", TemplateID: "tpl"})
		case r.URL.Path == "/process.Process/Start":
			raw, _ := ioReadEnvelopeBody(r)
			var req e2bclient.StartProcessRequest
			_ = json.Unmarshal(raw, &req)
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			if req.Process.Cmd == "echo" {
				writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte("ok\n")}})
				writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
				return
			}
			writeShimFrame(t, w, map[string]any{"start": map[string]any{"pid": 12}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-obs"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}` + "\n")}})
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	pool, _ := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-obs", DefaultTemplate: "tpl",
		ClientConfig: e2bclient.Config{
			APIURL:        srv.URL,
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(srv.URL, "http://"),
		},
	})
	spanRecorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	orch, err := managed.NewOrchestrator(managed.Config{
		Pool:   pool,
		Store:  managed.NewMemoryStore(),
		Blobs:  transcriptstore.NewMemoryBlobSink(),
		Tracer: tp.Tracer("managed-subspans"),
		Meter:  mp.Meter("managed-metrics"),
	})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	_, _ = orch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-sub-1", Domain: managed.DomainTask, ClusterID: "e2b-obs",
		Nodes: []managed.NodeSpec{{ID: "step-1", RuntimeID: "pi", Prompt: "hello", GateCommand: []string{"echo", "ok"}}},
	})
	if _, err := orch.ProcessOne(t.Context()); err != nil {
		t.Fatalf("ProcessOne with gate: %v", err)
	}

	ended := spanRecorder.Ended()
	for _, wantName := range []string{"managed.run", "managed.sandbox.provision", "managed.node", "managed.gate"} {
		if len(filterEndedSpans(ended, wantName)) != 1 {
			t.Fatalf("expected 1 span named %q, got spans=%v", wantName, spanNames(ended))
		}
	}

	// Verify ErrLeaseLost increments fusion.managed.lease.lost counter.
	lostOrch, err := managed.NewOrchestrator(managed.Config{
		Pool:          pool,
		Store:         leaseLostStore{Store: managed.NewMemoryStore()},
		Blobs:         transcriptstore.NewMemoryBlobSink(),
		Tracer:        tp.Tracer("managed-subspans"),
		Meter:         mp.Meter("managed-metrics"),
		LeaseDuration: 150 * time.Millisecond,
		NodeExecutor: func(ctx context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			<-ctx.Done()
			return managed.NodeResult{NodeID: node.ID}, ctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("NewOrchestrator lost: %v", err)
	}
	_, _ = lostOrch.SubmitRun(t.Context(), managed.RunSpec{
		WorkspaceID: "ws", RunID: "run-lost", Domain: managed.DomainTask, ClusterID: "e2b-obs",
		Nodes: []managed.NodeSpec{{ID: "step-1", Prompt: "wait"}},
	})
	if _, err := lostOrch.ProcessOne(t.Context()); err == nil {
		t.Fatal("expected context canceled on lease loss")
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatalf("metric Collect: %v", err)
	}
	seenMetrics := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			seenMetrics[m.Name] = true
		}
	}
	for _, wantMetric := range []string{
		"fusion.managed.sandbox.provision.duration_ms",
		"fusion.managed.node.duration_ms",
		"fusion.managed.blob.put.duration_ms",
		"fusion.managed.lease.lost",
	} {
		if !seenMetrics[wantMetric] {
			t.Fatalf("missing metric %q in collected metrics=%v", wantMetric, seenMetrics)
		}
	}

	// Verify S3BlobSink presign capability is preserved across observability wrapping.
	s3Sink, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint: "https://s3.invalid", Bucket: "b", AccessKeyID: "ak", SecretAccessKey: "sk",
	})
	if err != nil {
		t.Fatalf("NewS3BlobSink: %v", err)
	}
	s3Orch, err := managed.NewOrchestrator(managed.Config{
		Pool:  pool,
		Store: managed.NewMemoryStore(),
		Blobs: s3Sink,
		Meter: mp.Meter("managed-metrics"),
	})
	if err != nil {
		t.Fatalf("NewOrchestrator s3: %v", err)
	}
	type presigner interface {
		PresignArtifactPut(context.Context, string, int64, time.Duration) (string, error)
	}
	if _, ok := s3Orch.Blobs().(presigner); !ok {
		t.Fatalf("expected observed BlobSink to preserve PresignArtifactPut capability")
	}
}

func filterEndedSpans(spans []sdktrace.ReadOnlySpan, name string) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range spans {
		if s.Name() == name {
			out = append(out, s)
		}
	}
	return out
}

func spanNames(spans []sdktrace.ReadOnlySpan) []string {
	out := make([]string, 0, len(spans))
	for _, s := range spans {
		out = append(out, s.Name())
	}
	return out
}
