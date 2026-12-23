package remote

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRuntimeFailureDiagnosticsCrossProtoBoundary(t *testing.T) {
	want := agentruntime.RuntimePresentation{FailureReason: "upstream_unavailable", FailureStage: "model_response", FailureStatusCode: 503, FailureTransportCode: "Unavailable", FailureMessage: "模型服务暂时不可用"}
	got := decodePresentation(encodePresentation(want))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("presentation=%#v want=%#v", got, want)
	}
}

func TestRuntimeTransportFailureUsesStableGRPCCode(t *testing.T) {
	got := runtimeTransportFailure(status.Error(codes.Unavailable, "private endpoint detail")).Presentation
	if got.FailureStage != "runtime_transport" || got.FailureReason != "runtime_unavailable" || got.FailureTransportCode != "Unavailable" || got.FailureMessage != "远程运行服务暂时不可用" {
		t.Fatalf("presentation=%#v", got)
	}
}

func TestRuntimeTransportFailureDoesNotReportOKForMissingError(t *testing.T) {
	got := runtimeTransportFailure(nil).Presentation
	if got.FailureTransportCode != "" || got.FailureStage != "runtime_transport" || got.FailureReason != "runtime_unavailable" {
		t.Fatalf("presentation=%#v", got)
	}
}

func TestRuntimeTransportFailureDistinguishesCancellation(t *testing.T) {
	got := runtimeTransportFailure(context.Canceled).Presentation
	if got.FailureTransportCode != "Canceled" || got.FailureReason != "request_cancelled" || got.FailureMessage != "远程运行请求已取消" {
		t.Fatalf("presentation=%#v", got)
	}
}

func TestRuntimeTransportFailureMapsStandardDeadline(t *testing.T) {
	got := runtimeTransportFailure(context.DeadlineExceeded).Presentation
	if got.FailureTransportCode != "DeadlineExceeded" || got.FailureReason != "runtime_unavailable" || got.FailureMessage != "远程运行服务响应超时" {
		t.Fatalf("presentation=%#v", got)
	}
}

type diagnosticFailureRuntime struct{}

func (diagnosticFailureRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return agentruntime.RuntimeResult{Presentation: agentruntime.RuntimePresentation{
		FailureReason:        "upstream_unavailable",
		FailureStage:         "model_response",
		FailureStatusCode:    503,
		FailureTransportCode: "Unavailable",
		FailureMessage:       "模型服务暂时不可用",
	}}, errors.New("private runtime detail")
}

func TestRuntimeFailureDiagnosticsCrossActualRemoteStream(t *testing.T) {
	client, closeServer := startTestServerWithRuntime(t, testToken, testToken, diagnosticFailureRuntime{})
	defer closeServer()
	result, err := client.Run(t.Context(), agentruntime.RuntimeRequest{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "test", TurnID: "turn-1", WorkspaceID: "workspace-1", UserMessage: "help", Budget: agentruntime.RuntimeBudget{Timeout: time.Second, MaxModelCalls: 1}})
	if !errors.Is(err, ErrInvocation) {
		t.Fatalf("Run() error=%v", err)
	}
	want := agentruntime.RuntimePresentation{FailureReason: "upstream_unavailable", FailureStage: "model_response", FailureStatusCode: 503, FailureTransportCode: "Unavailable", FailureMessage: "模型服务暂时不可用"}
	if !reflect.DeepEqual(result.Presentation, want) {
		t.Fatalf("presentation=%#v want=%#v", result.Presentation, want)
	}
}
