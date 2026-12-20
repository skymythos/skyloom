package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestPlatformAssistantFailureReceiptDistinguishesRuntimeAndReport(t *testing.T) {
	for _, tc := range []struct {
		name, text, reason, runtimeStage, stage, code string
		err                                           error
	}{
		{name: "runtime", err: errors.New("secret-token"), stage: "runtime", code: "runtime_failed"},
		{name: "provider authentication", err: errors.New("secret-token"), reason: "authentication_failed", runtimeStage: "model_response", stage: "model_response", code: "authentication_failed"},
		{name: "tool execution", err: errors.New("secret-token"), reason: "tool_invocation_failed", runtimeStage: "tool_execution", stage: "tool_execution", code: "tool_invocation_failed"},
		{name: "unsafe stage", err: errors.New("secret-token"), runtimeStage: "secret-token", stage: "runtime", code: "runtime_failed"},
		{name: "unsafe category", err: errors.New("secret-token"), reason: "secret-token", stage: "runtime", code: "runtime_failed"},
		{name: "timeout", err: context.DeadlineExceeded, stage: "runtime", code: "timeout"},
		{name: "empty", stage: "report", code: "empty_report"},
		{name: "oversize", text: strings.Repeat("x", 25<<10), stage: "report", code: "report_too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAssistantDelegationFixture(t)
			f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				return agentruntime.RuntimeResult{Text: tc.text, Presentation: agentruntime.RuntimePresentation{FailureReason: tc.reason, FailureStage: tc.runtimeStage}}, tc.err
			})
			receipt := f.call(t, `{"question":"诊断"}`)
			if receipt.Status != "failed" || receipt.Failure == nil || receipt.Failure.Stage != tc.stage || receipt.Failure.Code != tc.code {
				t.Fatalf("failure=%#v", receipt)
			}
			payload, _ := json.Marshal(receipt)
			if strings.Contains(string(payload), "secret-token") || strings.Contains(receipt.Report, "JWT") {
				t.Fatalf("failure leaked dependency detail or invented JWT diagnosis: %s", payload)
			}
		})
	}
}

type assistantFailureModels struct {
	lockErr, resolveErr error
}

func (m assistantFailureModels) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return workspaceagent.ModelLock{}, m.lockErr
}
func (m assistantFailureModels) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return modelconfig.FrozenModel{}, m.resolveErr
}

func TestPlatformAssistantFailureRetainsLifecycleStageAndCause(t *testing.T) {
	dependency := errors.New("secret-token")
	for _, tc := range []struct {
		name, stage string
		setup       func(*assistantDelegationFixture)
		want        error
	}{
		{"availability", "availability", func(f *assistantDelegationFixture) { (*f.app.SidecarPtrForTest()) = nil }, workspaceagent.ErrCapabilityUnavailable},
		{"authorization", "authorization", func(f *assistantDelegationFixture) { f.principals.principal.WorkspaceIDs = nil }, workspaceagent.ErrForbidden},
		{"query tools", "query_tools", func(f *assistantDelegationFixture) { f.app.SidecarForTest().QueryTools = nil }, workspaceagent.ErrCapabilityUnavailable},
		{"sandbox tools", "sandbox_tools", func(f *assistantDelegationFixture) {
			f.app.SandboxDiagnostics = sandboxDiagnosticFunc(func(context.Context, identity.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				t.Fatal("sandbox diagnosis started without a local event recorder")
				return sandboxdiagnostic.Report{}, nil
			})
		}, workspaceagent.ErrCapabilityUnavailable},
		{"model lock", "model_lock", func(f *assistantDelegationFixture) {
			(*f.app.ModelsPtrForTest()) = assistantFailureModels{lockErr: dependency}
		}, dependency},
		{"model resolve", "model_resolve", func(f *assistantDelegationFixture) {
			(*f.app.ModelsPtrForTest()) = assistantFailureModels{resolveErr: dependency}
		}, dependency},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAssistantDelegationFixture(t)
			tc.setup(f)
			_, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, f.request())
			failure := workspaceagent.AssistantFailureDetails(err)
			if !errors.Is(err, tc.want) || failure.Stage != tc.stage || strings.Contains(err.Error(), "secret-token") {
				t.Fatalf("failure=%#v err=%v", failure, err)
			}
		})
	}
}

func TestPlatformAssistantFailureRetainsHistoryStage(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	request := f.request()
	request.Receipt.ParentDelegationID = "foreign-receipt"
	_, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, request)
	if !errors.Is(err, workspaceagent.ErrNotFound) || workspaceagent.AssistantFailureDetails(err).Stage != "history" {
		t.Fatalf("foreign receipt lost its failure stage: %v", err)
	}
}

func TestPlatformAssistantFailureTraceCorrelatesSafePersistedReceipt(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	f := newAssistantDelegationFixture(t)
	f.app.SidecarForTest().Runtime = &sidecarRuntime{err: errors.New("secret-token")}
	receipt := f.call(t, `{"question":"诊断 secret-question"}`)
	spans := exporter.GetSpans()
	if len(spans) != 1 || receipt.Failure == nil || receipt.Failure.TraceID == "" || receipt.Failure.TraceID != spans[0].SpanContext.TraceID().String() || spans[0].Status.Code != codes.Error {
		t.Fatalf("receipt=%#v spans=%#v", receipt, spans)
	}
	attrs := map[attribute.Key]string{}
	for _, attr := range spans[0].Attributes {
		attrs[attr.Key] = attr.Value.AsString()
	}
	if attrs["fusion.diagnostic.delegation_id"] != receipt.DelegationID || attrs["fusion.diagnostic.failure_stage"] != "runtime" || attrs["fusion.diagnostic.failure_code"] != "runtime_failed" {
		t.Fatalf("missing correlation: %v", attrs)
	}
	encoded, _ := json.Marshal(spans)
	if strings.Contains(string(encoded), "secret-token") || strings.Contains(string(encoded), "secret-question") {
		t.Fatalf("unsafe trace=%s", encoded)
	}
	detail, _ := f.service.GetConversation(t.Context(), "user-a", "workspace-a", f.request().ConversationID)
	for _, event := range detail.Events {
		if event.Type == "platform.assistant.delegation" && strings.Contains(string(event.Data), `"status":"failed"`) && !strings.Contains(string(event.Data), receipt.Failure.TraceID) {
			t.Fatal("failure Trace ID was not persisted")
		}
	}
}

func TestPlatformAssistantFailureClassificationsUseSafeCategories(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{context.Canceled, "canceled"}, {context.DeadlineExceeded, "timeout"}, {workspaceagent.ErrForbidden, "access_denied"},
		{workspaceagent.ErrQueryToolAuthorization, "access_denied"}, {workspaceagent.ErrNotFound, "not_found"}, {workspaceagent.ErrConflict, "state_changed"},
		{workspaceagent.ErrCapabilityUnavailable, "capability_unavailable"}, {workspaceagent.ErrQueryToolUnavailable, "capability_unavailable"},
		{errors.New("secret-token"), "dependency_failed"},
	} {
		if code := workspaceagent.AssistantErrorCode(tc.err); code != tc.code {
			t.Fatalf("code=%s want=%s", code, tc.code)
		}
		if failure := workspaceagent.AssistantFailureDetails(tc.err); failure.Stage != "delegation" || failure.Code != tc.code {
			t.Fatalf("failure=%#v", failure)
		}
	}
	for _, reason := range []string{"authentication_failed", "access_denied", "rate_limited", "timeout", "upstream_unavailable", "provider_rejected", "invalid_response", "empty_response", "connection_refused", "dns_failure", "output_token_limit", "incomplete_tool_call", "invalid_tool_arguments"} {
		if got := workspaceagent.AssistantRuntimeFailureCode(reason); got != reason {
			t.Fatalf("category=%s want=%s", got, reason)
		}
	}
}

func TestPlatformAssistantFailureCancellationAndReauthorizationStayFenced(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	ctx, cancel := context.WithCancel(identity.WithPrincipal(t.Context(), f.principal))
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		cancel()
		return agentruntime.RuntimeResult{}, ctx.Err()
	})
	if _, err := f.app.DelegatePlatformAssistant(ctx, f.principal, f.request()); !errors.Is(err, context.Canceled) || workspaceagent.AssistantFailureDetails(err).Code != "canceled" {
		t.Fatalf("cancellation=%v", err)
	}
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		f.principals.principal.WorkspaceIDs = nil
		return agentruntime.RuntimeResult{Text: "secret-report"}, nil
	})
	receipt, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, f.request())
	if !errors.Is(err, workspaceagent.ErrForbidden) || workspaceagent.AssistantFailureDetails(err).Stage != "final_authorization" || receipt.Report != "" {
		t.Fatalf("revoked report escaped: %#v %v", receipt, err)
	}
}
