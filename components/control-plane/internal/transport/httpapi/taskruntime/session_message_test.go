package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type sessionMessageSpy struct {
	taskcontract.TaskService
	err   error
	actor string
}

func (s *sessionMessageSpy) QueueMessage(ctx context.Context, _, _, _, _ string) error {
	principal, _ := iam.PrincipalFromContext(ctx)
	s.actor = principal.SubjectID
	return s.err
}
func TestSessionContinuationErrorsPreserveStableCodes(t *testing.T) {
	for _, tc := range []struct {
		err    error
		code   string
		status int
	}{
		{nil, "ok", http.StatusAccepted},
		{taskcontract.ErrSessionContinuationUnavailable, "session.continuation_unavailable", http.StatusConflict},
		{taskcontract.ErrSessionContinuationBusy, "session.continuation_busy", http.StatusConflict},
	} {
		t.Run(tc.code, func(t *testing.T) {
			spy := &sessionMessageSpy{err: tc.err}
			handler := New(Services{Tasks: taskcontract.Application{Tasks: spy}})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/session/send", strings.NewReader(`{"workspaceId":"w","taskId":"t","workNodeId":"code","message":"next"}`))
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(iam.WithPrincipal(req.Context(), iam.Principal{SubjectID: "actor", WorkspaceIDs: []string{"w"}}))
			result := httptest.NewRecorder()
			handler.sessionMessage(result, req, false)
			if result.Code != tc.status || !strings.Contains(result.Body.String(), `"code":"`+tc.code+`"`) || spy.actor != "actor" {
				t.Fatalf("response: %d %s actor=%s", result.Code, result.Body.String(), spy.actor)
			}
		})
	}
}

// 通过真实连接和幂等响应缓存验证长 turn 不受普通 HTTP 写超时截断。
type slowSessionMessage struct{ taskcontract.TaskService }

func (*slowSessionMessage) QueueMessage(context.Context, string, string, string, string) error {
	time.Sleep(60 * time.Millisecond)
	return nil
}
func TestSessionContinuationOutlivesHTTPWriteDeadlineWithIdempotency(t *testing.T) {
	handler := New(Services{Tasks: taskcontract.Application{Tasks: &slowSessionMessage{}}})
	wrapped := idempotency.Middleware(idempotencytest.NewMemoryStore(), handler)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "actor", WorkspaceIDs: []string{"w"}}))
		wrapped.ServeHTTP(w, r)
	}))
	server.Config.WriteTimeout = 20 * time.Millisecond
	server.Start()
	defer server.Close()
	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/session/send", strings.NewReader(`{"workspaceId":"w","taskId":"t","workNodeId":"code","message":"next"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "long-turn")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("status=%d", response.StatusCode)
	}
}
