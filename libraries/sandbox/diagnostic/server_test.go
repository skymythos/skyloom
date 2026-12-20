package sandboxdiagnostic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testRequest() Request {
	return Request{DelegationID: "delegation-1", ContextID: "context-1", UserID: "user-1",
		Question: "检查工作目录", Target: Target{Kind: "personal", ID: "sandbox-1", WorkspaceID: "workspace-1", Generation: 1}}
}

func startServer(t *testing.T, executor Executor, authorize func(context.Context, Request) error) (*Client, string) {
	t.Helper()
	server := httptest.NewTLSServer(NewHandler(executor, authorize))
	t.Cleanup(server.Close)
	return &Client{HTTP: server.Client()}, server.URL
}

func allow(context.Context, Request) error { return nil }

func TestHTTPDiagnosticSuccessAndIdempotency(t *testing.T) {
	var calls atomic.Int32
	var authCalls atomic.Int32
	client, endpoint := startServer(t, ExecutorFunc(func(_ context.Context, request Request) (Report, error) {
		calls.Add(1)
		return Report{Text: "working directory is available", Evidence: []Evidence{{Source: "pwd", Text: "/workspace"}}}, nil
	}), func(context.Context, Request) error { authCalls.Add(1); return nil })
	request := testRequest()
	for range 2 {
		report, err := client.Diagnose(t.Context(), endpoint, request)
		if err != nil || report.Status != "completed" || report.Target != request.Target || report.DelegationID != request.DelegationID {
			t.Fatalf("report=%+v err=%v", report, err)
		}
	}
	task, err := client.GetTask(t.Context(), endpoint, request)
	if err != nil || task.Status.State != stateCompleted {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	if calls.Load() != 1 || authCalls.Load() != 3 {
		t.Fatalf("execute=%d authorize=%d", calls.Load(), authCalls.Load())
	}
	request.Question = "different question"
	_, err = client.Diagnose(t.Context(), endpoint, request)
	assertRPCCode(t, err, -32602)
	_, err = client.CancelTask(t.Context(), endpoint, request)
	assertRPCCode(t, err, -32003)
}

func TestFailedTaskAndSecretRedaction(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "report", true: "error"}[fail], func(t *testing.T) {
			request := testRequest()
			request.Model = &Model{APIKey: "test-secret-value"}
			client, endpoint := startServer(t, ExecutorFunc(func(context.Context, Request) (Report, error) {
				if fail {
					return Report{}, errors.New("backend rejected test-secret-value")
				}
				return Report{Text: "test-secret-value", Evidence: []Evidence{{Source: "test-secret-value", Text: "test-secret-value"}},
					Limitations: []string{"test-secret-value"}}, nil
			}), allow)
			report, err := client.Diagnose(t.Context(), endpoint, request)
			if fail && err == nil {
				t.Fatal("failed task reported success")
			}
			if !fail && err != nil {
				t.Fatal(err)
			}
			if strings.Contains(report.Text, request.Model.APIKey) {
				t.Fatal("secret in report")
			}
			task, err := client.GetTask(t.Context(), endpoint, request)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(task)
			if strings.Contains(string(raw), request.Model.APIKey) {
				t.Fatal("secret in task")
			}
			if fail && task.Status.State != stateFailed {
				t.Fatalf("state=%s", task.Status.State)
			}
		})
	}
}

func TestEveryOperationReauthorizesOriginalTarget(t *testing.T) {
	var revoked atomic.Bool
	client, endpoint := startServer(t, ExecutorFunc(func(context.Context, Request) (Report, error) {
		return Report{Text: "ok"}, nil
	}), func(_ context.Context, request Request) error {
		if revoked.Load() || request.Target.Generation != 1 {
			return errors.New("stale generation")
		}
		return nil
	})
	request := testRequest()
	if _, err := client.Diagnose(t.Context(), endpoint, request); err != nil {
		t.Fatal(err)
	}
	other := request
	other.UserID = "user-2"
	_, err := client.GetTask(t.Context(), endpoint, other)
	assertRPCCode(t, err, -32001)
	_, err = client.CancelTask(t.Context(), endpoint, other)
	assertRPCCode(t, err, -32001)
	revoked.Store(true)
	_, err = client.GetTask(t.Context(), endpoint, request)
	assertRPCCode(t, err, -32001)
	_, err = client.CancelTask(t.Context(), endpoint, request)
	assertRPCCode(t, err, -32001)
	_, err = client.Diagnose(t.Context(), endpoint, request)
	assertRPCCode(t, err, -32001)
}

func assertRPCCode(t *testing.T, err error, code int) {
	t.Helper()
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != code {
		t.Fatalf("expected RPC code %d, got %v", code, err)
	}
}

func TestHeaderCannotBeChosenByMessage(t *testing.T) {
	var executed atomic.Bool
	handler := NewHandler(ExecutorFunc(func(context.Context, Request) (Report, error) {
		executed.Store(true)
		return Report{}, nil
	}), allow)
	request := testRequest()
	params, _ := json.Marshal(makeMessage(request))
	body, _ := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`"delegation-1"`), Method: "SendMessage", Params: params})
	for _, user := range []string{"", "user-2"} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
		req.Header.Set(UserHeader, user)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if !strings.Contains(response.Body.String(), "access denied") {
			t.Fatal(response.Body.String())
		}
	}
	if executed.Load() {
		t.Fatal("unauthorized executor invocation")
	}
}

func TestContextCancellationReachesExecutor(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	client, endpoint := startServer(t, ExecutorFunc(func(ctx context.Context, _ Request) (Report, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return Report{}, ctx.Err()
	}), allow)
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := client.Diagnose(ctx, endpoint, testRequest()); result <- err }()
	<-started
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("executor did not observe HTTP cancellation")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}
