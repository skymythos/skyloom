package sandboxdiagnostic

import (
	"context"
	"strings"
	"testing"
)

func TestExecutorTerminalFailuresRemainFailures(t *testing.T) {
	cases := []struct {
		name    string
		execute ExecutorFunc
		state   string
	}{
		{name: "failed report", state: stateFailed, execute: func(context.Context, Request) (Report, error) {
			return Report{Status: "failed", Text: "private error"}, nil
		}},
		{name: "canceled report", state: stateCanceled, execute: func(context.Context, Request) (Report, error) {
			return Report{Status: "canceled"}, nil
		}},
		{name: "panic", state: stateFailed, execute: func(context.Context, Request) (Report, error) {
			panic("private panic")
		}},
		{name: "oversized report", state: stateFailed, execute: func(context.Context, Request) (Report, error) {
			return Report{Text: strings.Repeat("x", maxBodyBytes)}, nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, endpoint := startServer(t, tc.execute, allow)
			request := testRequest()
			if _, err := client.Diagnose(t.Context(), endpoint, request); err == nil {
				t.Fatal("terminal failure reported success")
			}
			task, err := client.GetTask(t.Context(), endpoint, request)
			if err != nil || task.Status.State != tc.state {
				t.Fatalf("task=%+v err=%v", task, err)
			}
			// panic 及异常报告也必须完成占位，重试不能永久等待或再次执行。
			if _, err := client.Diagnose(t.Context(), endpoint, request); err == nil {
				t.Fatal("replayed failure reported success")
			}
		})
	}
}

func TestRequestBoundaryValidation(t *testing.T) {
	mutations := []func(*Request){
		func(r *Request) { r.UserID = "" },
		func(r *Request) { r.ParentDelegationID = strings.Repeat("x", 257) },
		func(r *Request) { r.Question = " " },
		func(r *Request) { r.Target.Attempt = -1 },
		func(r *Request) { r.History = []Message{{Role: "system", Text: "unauthorized role"}} },
		func(r *Request) { r.History = []Message{{Role: "user", Text: strings.Repeat("x", (64<<10)+1)}} },
		func(r *Request) { r.Model = &Model{MaxOutputTokens: -1} },
	}
	for i, mutate := range mutations {
		request := testRequest()
		mutate(&request)
		if err := validateRequest(request); err == nil {
			t.Fatalf("invalid request %d accepted", i)
		}
	}
	request := testRequest()
	request.History = []Message{{Role: "user", Text: "previous question"}, {Role: "assistant", Text: "previous answer"}}
	if err := validateRequest(request); err != nil {
		t.Fatal(err)
	}
}
