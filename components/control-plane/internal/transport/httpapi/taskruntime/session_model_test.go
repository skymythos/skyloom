package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type sessionModelSpy struct {
	taskcontract.TaskService
	calls                 int
	actor, session, model string
	force                 bool
}

func (s *sessionModelSpy) SendSessionMessageWithModel(_ context.Context, workspace, task, node, actor, session, message string, model taskcontract.ModelRef, force bool) error {
	s.calls++
	s.actor = actor
	s.session = session
	s.model = model.Model
	s.force = force
	return nil
}
func TestSessionModelRequestUsesAuthenticatedActorAndCannotChangeCLI(t *testing.T) {
	spy := &sessionModelSpy{}
	handler := New(Services{Tasks: taskcontract.Application{Tasks: spy, SessionModels: spy}})
	for _, force := range []bool{false, true} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/session/send", strings.NewReader(`{"workspaceId":"w","taskId":"t","workNodeId":"code","message":"next","sessionId":"s","modelRef":{"gatewayId":"g","model":"review"}}`))
		request.Header.Set("Content-Type", "application/json")
		request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "actor", WorkspaceIDs: []string{"w"}}))
		response := httptest.NewRecorder()
		handler.sessionMessage(response, request, force)
		if response.Code != http.StatusAccepted || spy.actor != "actor" || spy.session != "s" || spy.model != "review" || spy.force != force {
			t.Fatalf("unexpected response %d %s, spy %#v", response.Code, response.Body.String(), spy)
		}
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/session/send", strings.NewReader(`{"workspaceId":"w","taskId":"t","workNodeId":"code","message":"next","runtimeId":"claude"}`))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "actor", WorkspaceIDs: []string{"w"}}))
	response := httptest.NewRecorder()
	handler.sessionMessage(response, request, false)
	if response.Code != http.StatusBadRequest || spy.calls != 2 {
		t.Fatalf("CLI mutation must be rejected: %d %s", response.Code, response.Body.String())
	}
}
