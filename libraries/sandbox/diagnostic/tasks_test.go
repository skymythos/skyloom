package sandboxdiagnostic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentSendGetAndCancel(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	client, endpoint := startServer(t, ExecutorFunc(func(ctx context.Context, _ Request) (Report, error) {
		calls.Add(1)
		close(started)
		<-ctx.Done()
		return Report{}, ctx.Err()
	}), allow)
	request := testRequest()
	results := make(chan error, 2)
	go func() { _, err := client.Diagnose(t.Context(), endpoint, request); results <- err }()
	<-started
	go func() { _, err := client.Diagnose(t.Context(), endpoint, request); results <- err }()
	task, err := client.GetTask(t.Context(), endpoint, request)
	if err != nil || task.Status.State != stateWorking {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	task, err = client.CancelTask(t.Context(), endpoint, request)
	if err != nil || task.Status.State != stateCanceled {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	for range 2 {
		select {
		case err := <-results:
			if err == nil {
				t.Fatal("cancellation reported success")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("canceled request did not finish")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("executor called %d times", calls.Load())
	}
	task, err = client.CancelTask(t.Context(), endpoint, request)
	if err != nil || task.Status.State != stateCanceled {
		t.Fatalf("repeat cancel: %+v %v", task, err)
	}
}

func TestCacheCapacityAndTTL(t *testing.T) {
	h := NewHandler(ExecutorFunc(func(context.Context, Request) (Report, error) { return Report{}, nil }), allow).(*handler)
	var first *execution
	for i := range maxTasks {
		request := testRequest()
		request.DelegationID = fmt.Sprintf("delegation-%d", i)
		task, owner, err := h.acquire(t.Context(), request)
		if err != nil || !owner {
			t.Fatalf("acquire %d: %v", i, err)
		}
		defer task.cancel()
		if i == 0 {
			first = task
		}
	}
	request := testRequest()
	request.DelegationID = "extra"
	_, _, err := h.acquire(t.Context(), request)
	if err == nil || err.Code != -32004 {
		t.Fatalf("capacity error=%v", err)
	}
	// 取消状态仍在运行的任务不能被淘汰；只有执行器退出才产生可回收项。
	h.mu.Lock()
	first.state = stateCanceled
	h.mu.Unlock()
	_, _, err = h.acquire(t.Context(), request)
	if err == nil {
		t.Fatal("running canceled task evicted")
	}
	first.cancel()
	h.execute(first)
	task, owner, rpcErr := h.acquire(t.Context(), request)
	if rpcErr != nil || !owner {
		t.Fatalf("completed task not evicted: %v", rpcErr)
	}
	defer task.cancel()
	h.mu.Lock()
	task.running = false
	task.finished = time.Now().Add(-taskTTL - time.Second)
	h.prune(time.Now())
	_, exists := h.tasks[request.DelegationID]
	h.mu.Unlock()
	if exists {
		t.Fatal("expired completed result retained")
	}
}

func TestEndpointRestrictions(t *testing.T) {
	for _, endpoint := range []string{"http://127.0.0.1", "https://example.com", "https://u:p@127.0.0.1",
		"https://127.0.0.1?x=1", "https://127.0.0.1?", "https://127.0.0.1#fragment"} {
		if err := validateEndpoint(endpoint); err == nil {
			t.Fatalf("accepted %s", endpoint)
		}
	}
	for _, endpoint := range []string{"https://127.0.0.1/a2a", "https://[::1]:9443/a2a"} {
		if err := validateEndpoint(endpoint); err != nil {
			t.Fatalf("rejected %s: %v", endpoint, err)
		}
	}
}

func TestClientRejectsRedirectAndMismatchedTask(t *testing.T) {
	var leaked atomic.Bool
	destination := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Store(true) }))
	defer destination.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := &Client{HTTP: server.Client()}
	if _, err := client.Diagnose(t.Context(), server.URL, testRequest()); err == nil {
		t.Fatal("redirect accepted")
	}
	if leaked.Load() {
		t.Fatal("request forwarded to redirect target")
	}
	response := httptest.NewRecorder()
	writeRPC(response, json.RawMessage(`"delegation-1"`), Task{ID: "other", ContextID: "context-1"}, nil)
	_, err := decodeResponse(response.Result(), json.RawMessage(`"delegation-1"`), testRequest())
	if err == nil {
		t.Fatal("mismatched task accepted")
	}
}

func TestInvalidProtocolAndFailClosed(t *testing.T) {
	h := NewHandler(nil, nil)
	for _, body := range []string{`{`, `{"jsonrpc":"1.0","id":"x"}`, `{"jsonrpc":"2.0","id":"x","method":"Unknown"}`,
		`{"jsonrpc":"2.0","id":"x","method":"SendMessage","params":{}}`, strings.Repeat("x", maxBodyBytes+1)} {
		response := httptest.NewRecorder()
		h.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		var envelope rpcResponse
		if json.Unmarshal(response.Body.Bytes(), &envelope) != nil || envelope.Error == nil {
			t.Fatal(response.Body.String())
		}
	}
	client, endpoint := startServer(t, ExecutorFunc(func(context.Context, Request) (Report, error) { return Report{}, nil }), nil)
	_, err := client.Diagnose(t.Context(), endpoint, testRequest())
	assertRPCCode(t, err, -32001)
	request := testRequest()
	request.Target.Generation = 2
	client, endpoint = startServer(t, ExecutorFunc(func(context.Context, Request) (Report, error) { return Report{}, nil }),
		func(context.Context, Request) error { return errors.New("old target") })
	_, err = client.Diagnose(t.Context(), endpoint, request)
	assertRPCCode(t, err, -32001)
}
