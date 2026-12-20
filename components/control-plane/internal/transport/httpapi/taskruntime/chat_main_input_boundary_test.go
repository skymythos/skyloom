package taskruntime

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var mainInputBoundaryEndpoints = []struct{ path, body string }{
	{"main-input-send", `{"workspaceId":"w","conversationId":"main","text":"补充"}`},
	{"main-input-stop", `{"workspaceId":"w","conversationId":"main","turnId":"active-main","expectedRevision":2}`},
}

type mainInputBoundaryCase struct {
	name, body       string
	authenticated    bool
	serviceAvailable bool
	status           int
}

// 认证、工作区和服务能力门禁必须先拒绝，不能先登记输入或停止执行。
func TestMainInputHTTPRejectsInvalidRequestsBeforeAnyMutation(t *testing.T) {
	for _, endpoint := range mainInputBoundaryEndpoints {
		cases := []mainInputBoundaryCase{
			{"malformed", `{`, true, true, http.StatusBadRequest},
			{"anonymous", endpoint.body, false, true, http.StatusUnauthorized},
			{"foreign-workspace", strings.Replace(endpoint.body, `"w"`, `"other"`, 1), true, true, http.StatusForbidden},
			{"service-unavailable", endpoint.body, true, false, http.StatusServiceUnavailable},
			{"forged-stop-marker", strings.TrimSuffix(endpoint.body, "}") + `,"mainInputStop":true}`, true, true, http.StatusBadRequest},
		}
		for _, scenario := range cases {
			t.Run(endpoint.path+"/"+scenario.name, func(t *testing.T) {
				assertMainInputBoundary(t, endpoint.path, scenario)
			})
		}
	}
}

func assertMainInputBoundary(t *testing.T, path string, scenario mainInputBoundaryCase) {
	t.Helper()
	stub := &mainInputHTTPStub{}
	services := Services{}
	if scenario.serviceAvailable {
		services.Chat = stub
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/chat/"+path, bytes.NewBufferString(scenario.body))
	if scenario.authenticated {
		request = authenticatedRequest(http.MethodPost, "/api/v1/chat/"+path, []byte(scenario.body))
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "stable-input-key")
	response := httptest.NewRecorder()
	New(services).ServeHTTP(response, request)
	if response.Code != scenario.status || stub.inputCalls != 0 || stub.stopCalls != 0 || stub.reads != 0 || stub.legacyCancels != 0 {
		t.Fatalf("rejection performed a mutation: status=%d calls=%d/%d/%d body=%s", response.Code, stub.inputCalls, stub.stopCalls, stub.reads, response.Body.String())
	}
}

type legacyMainInputHTTPStub struct {
	chatFilesStub
	cancels int
}

func (s *legacyMainInputHTTPStub) CancelTurn(context.Context, iam.Principal, chat.CancelTurnRequest) (chat.Turn, chat.Event, error) {
	s.cancels++
	return chat.Turn{}, chat.Event{}, nil
}

// 老服务缺少专用接口时不能降级成新 Turn 或会连带 Root 的普通取消。
func TestMainInputHTTPMissingCapabilityNeverFallsBackToLegacyMutation(t *testing.T) {
	for _, endpoint := range mainInputBoundaryEndpoints {
		t.Run(endpoint.path, func(t *testing.T) {
			stub := &legacyMainInputHTTPStub{}
			request := authenticatedRequest(http.MethodPost, "/api/v1/chat/"+endpoint.path, []byte(endpoint.body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "stable-input-key")
			response := httptest.NewRecorder()
			New(Services{Chat: stub}).ServeHTTP(response, request)
			if response.Code != http.StatusServiceUnavailable || stub.submitRequest.IdempotencyKey != "" || stub.cancels != 0 {
				t.Fatalf("unsupported capability changed legacy execution: %d %+v", response.Code, stub)
			}
		})
	}
}

// 写入已受理而快照回读失败时，仅报告失败；不能重发未知副作用或补做取消。
func TestMainInputHTTPReadFailureNeverRepeatsAcceptedMutation(t *testing.T) {
	for _, endpoint := range mainInputBoundaryEndpoints {
		t.Run(endpoint.path, func(t *testing.T) {
			stub := &mainInputHTTPStub{getErr: chat.ErrAgentServerUnavailable}
			request := authenticatedRequest(http.MethodPost, "/api/v1/chat/"+endpoint.path, []byte(endpoint.body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "stable-input-key")
			response := httptest.NewRecorder()
			New(Services{Chat: stub}).ServeHTTP(response, request)
			if response.Code != http.StatusServiceUnavailable || stub.inputCalls+stub.stopCalls != 1 || stub.reads != 1 || stub.submitRequest.IdempotencyKey != "" || stub.legacyCancels != 0 {
				t.Fatalf("read failure retried or cancelled mutation: status=%d calls=%d/%d/%d", response.Code, stub.inputCalls, stub.stopCalls, stub.reads)
			}
		})
	}
}

func TestMainInputHTTPStopDenialDoesNotReadOrCancelAnotherExecution(t *testing.T) {
	stub := &mainInputHTTPStub{err: chat.ErrForbidden}
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/main-input-stop", []byte(mainInputBoundaryEndpoints[1].body))
	response := httptest.NewRecorder()
	New(Services{Chat: stub}).ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || stub.stopCalls != 1 || stub.inputCalls != 0 || stub.reads != 0 || stub.legacyCancels != 0 {
		t.Fatalf("denied stop escaped target: status=%d calls=%d/%d/%d", response.Code, stub.inputCalls, stub.stopCalls, stub.reads)
	}
}
