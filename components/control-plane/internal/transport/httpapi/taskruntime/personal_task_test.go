package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type personalTaskFixture struct{ request taskcontract.CreateRequest }

func (p *personalTaskFixture) CreatePersonal(_ context.Context, r taskcontract.CreateRequest) (string, error) {
	p.request = r
	return "canonical-personal-task", nil
}
func TestPersonalTaskRequiresBrowserAndCanonicalPort(t *testing.T) {
	for _, browser := range []bool{false, true} {
		t.Run(map[bool]string{false: "automation principal", true: "browser"}[browser], func(t *testing.T) {
			normal, personal := &fakeTasks{}, &personalTaskFixture{}
			handler := New(Services{Tasks: taskcontract.Application{Tasks: normal, PersonalTasks: personal}, PersonalRunnerBrowser: func(r *http.Request) (iam.Principal, bool) {
				p, _ := iam.PrincipalFromContext(r.Context())
				return p, browser
			}})
			request := authenticatedRequest(http.MethodPost, "/api/v1/task/create", []byte(`{"workspaceId":"w","title":"text","modelSource":"subscription","runtimeId":"codex","requirementText":"hello","modelRef":{"model":"subscription-model"}}`))
			request.Header.Set("Idempotency-Key", "key")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			expected := http.StatusForbidden
			if browser {
				expected = http.StatusAccepted
			}
			if response.Code != expected || normal.created.WorkspaceID != "" {
				t.Fatalf("status=%d body=%s normal=%+v", response.Code, response.Body, normal.created)
			}
			if browser && (personal.request.CreatedByUserID != "user-1" || personal.request.RuntimeID != "codex" || personal.request.RequirementText != "hello") {
				t.Fatalf("lost canonical request %+v", personal.request)
			}
		})
	}
}

type officialTaskFixture struct {
	*fakeTasks
	request taskcontract.CreateRequest
	userID  string
}

func (p *officialTaskFixture) CreatePersonalProviderTask(ctx context.Context, r taskcontract.CreateRequest) (string, error) {
	p.request = r
	principal, _ := iam.PrincipalFromContext(ctx)
	p.userID = principal.SubjectID
	return "cloud-task", nil
}

func TestOfficialModelUsesCanonicalCloudTaskPortWithoutRunner(t *testing.T) {
	tasks := &officialTaskFixture{fakeTasks: &fakeTasks{}}
	h := New(Services{Tasks: taskcontract.Application{Tasks: tasks}, BrowserSession: testOfficialModelBrowser("user-1")})
	req := authenticatedRequest(http.MethodPost, "/api/v1/task/create", []byte(`{"workspaceId":"w","title":"normal","modelRef":{"gatewayId":"personal-openai","model":"gpt-5.4"}}`))
	req.Header.Set("Idempotency-Key", "cloud-task")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted || tasks.created.WorkspaceID != "" || tasks.userID != "user-1" ||
		tasks.request.CreatedByUserID != tasks.userID || tasks.request.ModelSource == "subscription" {
		t.Fatalf("wrong task binding: %d, user=%s, request=%+v", w.Code, tasks.userID, tasks.request)
	}
}
