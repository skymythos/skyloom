package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	task "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	policy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	queue "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type composerTasks struct {
	*fakeTasks
	err     error
	query   task.SessionComposerQuery
	message task.SessionComposerMessage
	control task.SessionComposerControl
}

func (s *composerTasks) ReadSessionComposer(_ context.Context, _ iam.Principal, q task.SessionComposerQuery) (json.RawMessage, error) {
	s.query = q
	return json.RawMessage(`{"revision":1,"items":[]}`), s.err
}
func (s *composerTasks) SendComposerMessage(_ context.Context, _ iam.Principal, q task.SessionComposerMessage) (queue.SessionQueue, error) {
	s.message = q
	return queue.SessionQueue{}, s.err
}
func (s *composerTasks) ControlSessionQueue(_ context.Context, _ iam.Principal, q task.SessionComposerControl) (queue.SessionQueue, error) {
	s.control = q
	return queue.SessionQueue{}, s.err
}
func TestSessionComposerHTTPPreservesNativeScopeAndQueueRevision(t *testing.T) {
	service := &composerTasks{fakeTasks: &fakeTasks{}}
	handler := New(Services{Tasks: task.Application{Tasks: service}})
	req := authenticatedRequest(http.MethodGet, "/api/v1/session/composer?workspaceId=w&taskId=t&workNodeId=code&sessionId=native&kind=configuration&gatewayId=g&model=coding", nil)
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	if out.Code != http.StatusOK || service.query.SessionID != "native" || service.query.ModelRef.Model != "coding" {
		t.Fatal(out.Code, out.Body.String(), service.query)
	}
	cases := []struct {
		path, body string
		want       int
	}{{"/api/v1/session/composer/send", `{"workspaceId":"w","taskId":"t","workNodeId":"code","sessionId":"native","messageId":"one","message":"text","composer":{"thinking":{"configId":"effort","value":"high"}}}`, http.StatusAccepted}, {"/api/v1/session/queue/control", `{"workspaceId":"w","taskId":"t","workNodeId":"code","action":"begin_edit","expectedSessionId":"native","expectedCurrentSessionId":"native","expectedAttempt":2,"expectedQueueRevision":7,"turnId":"one","expectedRevision":3}`, http.StatusOK}}
	for _, c := range cases {
		out = httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodPost, c.path, []byte(c.body)))
		if out.Code != c.want {
			t.Fatal(out.Code, out.Body.String())
		}
	}
	if service.control.ExpectedQueueRevision != 7 || service.control.ExpectedAttempt != 2 || service.message.Composer.Thinking.Value != "high" {
		t.Fatal("native input was lost")
	}
}
func TestSessionComposerHTTPMapsConflictAndNeverLeaksPrivateDiagnostics(t *testing.T) {
	service := &composerTasks{fakeTasks: &fakeTasks{}}
	handler := New(Services{Tasks: task.Application{Tasks: service}})
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{task.ErrTaskNotFound, 404, "task.not_found"},
		{policy.ErrForbidden, 403, "task.forbidden"},
		{task.ErrSessionChanged, 409, "session.composer_changed"},
		{task.ErrSessionContinuationUnavailable, 409, "session.continuation_unavailable"},
		{runnerport.ErrSessionContinuationUnavailable, 409, "session.continuation_unavailable"},
		{errors.New("owner-secret /private/home"), 503, "task.model_policy_unavailable"},
	}
	for _, c := range cases {
		service.err = c.err
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodGet, "/api/v1/session/composer?workspaceId=w&taskId=t&workNodeId=code&kind=queue", nil))
		body := out.Body.String()
		if out.Code != c.status || strings.Contains(body, "owner-secret") || !strings.Contains(body, `"`+c.code+`"`) {
			t.Fatal(out.Code, body)
		}
		isContinuationUnavailable := errors.Is(c.err, task.ErrSessionContinuationUnavailable) || errors.Is(c.err, runnerport.ErrSessionContinuationUnavailable)
		if isContinuationUnavailable && strings.Contains(body, "task.model_policy_unavailable") {
			t.Fatal("continuation unavailable leaked model policy error:", body)
		}
	}
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, authenticatedRequest(http.MethodGet, "/api/v1/session/composer?workspaceId=w&taskId=t&workNodeId=code&kind=unknown", nil))
	if out.Code != 400 {
		t.Fatal(out.Code)
	}
}

func TestSessionComposerHTTPRejectsMissingCapabilityForeignWorkspaceAndBadBody(t *testing.T) {
	service := &composerTasks{fakeTasks: &fakeTasks{}}
	for _, application := range []task.Application{{Tasks: service}, {Tasks: &fakeTasks{}}} {
		tasks := application.Tasks
		h := New(Services{Tasks: application})
		for _, query := range []string{"?workspaceId=foreign&taskId=t&workNodeId=n&kind=queue", "?workspaceId=w&taskId=t&workNodeId=n&kind=queue", "?workspaceId=w"} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, authenticatedRequest(http.MethodGet, "/api/v1/session/composer"+query, nil))
			if tasks != service && w.Code < 400 {
				t.Fatal("missing capability accepted")
			}
			if strings.Contains(query, "foreign") && w.Code != http.StatusForbidden {
				t.Fatal(w.Code)
			}
		}
		for _, path := range []string{"/api/v1/session/composer/send", "/api/v1/session/queue/control"} {
			for _, body := range []string{`{`, `{"workspaceId":"foreign"}`, `{"workspaceId":"w"}`} {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, authenticatedRequest(http.MethodPost, path, []byte(body)))
				if tasks != service && w.Code < 400 {
					t.Fatal("missing write capability accepted", w.Code)
				}
			}
		}
	}
}
