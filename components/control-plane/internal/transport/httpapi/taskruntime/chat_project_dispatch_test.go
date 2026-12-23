package taskruntime

import (
	"context"
	"net/http"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type projectDispatchHTTPStub struct {
	*chatFilesStub
	request  workspaceagent.ProjectThreadDispatchRequest
	decision workspaceagent.ProjectThreadDispatchDecision
	actor    string
	called   string
	err      error
}

func (s *projectDispatchHTTPStub) DispatchProjectThread(_ context.Context, p iam.Principal, q workspaceagent.ProjectThreadDispatchRequest) (workspaceagent.ProjectThreadDispatchOperation, error) {
	s.actor, s.called, s.request = p.SubjectID, "dispatch", q
	return workspaceagent.ProjectThreadDispatchOperation{ProjectThreadDispatchRequest: q, Phase: "awaiting_approval"}, s.err
}
func (s *projectDispatchHTTPStub) GetProjectThreadDispatch(_ context.Context, p iam.Principal, workspace, project, parent, item string, revision uint64) (workspaceagent.ProjectThreadDispatchOperation, error) {
	s.actor, s.called = p.SubjectID, "get"
	s.request = workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: workspace, ProjectID: project, ParentConversationID: parent, WorkItemID: item, OperationRevision: revision}
	return workspaceagent.ProjectThreadDispatchOperation{ProjectThreadDispatchRequest: s.request}, s.err
}
func (s *projectDispatchHTTPStub) ListProjectThreadDispatches(_ context.Context, p iam.Principal, workspace, project, parent string) ([]workspaceagent.ProjectThreadDispatchOperation, error) {
	s.actor, s.called = p.SubjectID, "list"
	s.request = workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: workspace, ProjectID: project, ParentConversationID: parent}
	return nil, s.err
}
func (s *projectDispatchHTTPStub) DecideProjectThreadDispatch(_ context.Context, p iam.Principal, q workspaceagent.ProjectThreadDispatchDecision) (workspaceagent.ProjectThreadDispatchOperation, error) {
	s.actor, s.called, s.decision = p.SubjectID, "decide", q
	return workspaceagent.ProjectThreadDispatchOperation{ID: "dispatch-current", Revision: 9, Phase: "pending_capacity"}, s.err
}
func (s *projectDispatchHTTPStub) CancelProjectThreadDispatch(_ context.Context, p iam.Principal, q workspaceagent.ProjectThreadDispatchDecision) (workspaceagent.ProjectThreadDispatchOperation, error) {
	s.actor, s.called, s.decision = p.SubjectID, "cancel", q
	return workspaceagent.ProjectThreadDispatchOperation{Phase: "cancel_requested"}, s.err
}

func TestProjectDispatchHTTPBindsHumanAndTransportIdentity(t *testing.T) {
	s := &projectDispatchHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	value := `{"workspaceId":"w","projectId":"p","parentConversationId":"main","workItemId":"work-1","operationRevision":1,"title":"核对","objective":"检查协议","acceptanceCriteria":["给出证据"],"requestId":"model-key"}`
	w := callThreadHTTP(h, http.MethodPost, "project-thread-dispatch", value, "http-key")
	if w.Code != http.StatusOK || s.actor != "user-1" || s.request.RequestID != "http-key" || s.request.SourceTurnID != "" {
		t.Fatalf("request=%+v actor=%s response=%d %s", s.request, s.actor, w.Code, w.Body.String())
	}
	for _, injected := range []string{`"sourceTurnId":"foreign"`, `"userId":"foreign"`, `"organizationId":"foreign"`, `"approved":true`} {
		s.called = ""
		body := strings.TrimSuffix(value, "}") + "," + injected + "}"
		w = callThreadHTTP(h, http.MethodPost, "project-thread-dispatch", body, "k")
		if w.Code != http.StatusBadRequest || s.called != "" {
			t.Fatalf("injection=%s response=%d %s", injected, w.Code, w.Body.String())
		}
	}
}

func TestProjectDispatchHTTPDecisionPreservesRevisionAndDigest(t *testing.T) {
	s := &projectDispatchHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	body := `{"workspaceId":"w","projectId":"p","parentConversationId":"main","workItemId":"work","operationRevision":2,"expectedRevision":7,"requestSha256":"` + strings.Repeat("a", 64) + `","decision":"approve"}`
	for _, action := range []string{"decision", "cancel"} {
		w := callThreadHTTP(h, http.MethodPost, "project-thread-dispatch-"+action, body, "human-command")
		if w.Code != http.StatusOK || s.actor != "user-1" || s.decision.ExpectedRevision != 7 || s.decision.OperationRevision != 2 || s.decision.RequestSHA256 != strings.Repeat("a", 64) || s.decision.RequestID != "human-command" {
			t.Fatalf("%s decision=%+v response=%d %s", action, s.decision, w.Code, w.Body.String())
		}
	}
	s.err = workspaceagent.ErrConflict
	w := callThreadHTTP(h, http.MethodPost, "project-thread-dispatch-decision", body, "k")
	if w.Code != http.StatusConflict {
		t.Fatalf("conflict became success: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"current"`) || !strings.Contains(w.Body.String(), `"revision":9`) {
		t.Fatalf("conflict lost latest state: %s", w.Body.String())
	}
	s.err = workspaceagent.ErrIdempotencyConflict
	w = callThreadHTTP(h, http.MethodPost, "project-thread-dispatch-decision", body, "k")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"chat.idempotency_conflict"`) || !strings.Contains(w.Body.String(), `"current"`) {
		t.Fatalf("business-key conflict lost identity: %d %s", w.Code, w.Body.String())
	}
}

func TestProjectDispatchHTTPQueriesAndMissingCapabilities(t *testing.T) {
	s := &projectDispatchHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	base := "project-thread-dispatch-get?workspaceId=w&projectId=p&parentConversationId=main&workItemId=work&operationRevision="
	for _, revision := range []string{"0", "-1", "wrong"} {
		w := callThreadHTTP(h, http.MethodGet, base+revision, "", "")
		if w.Code != http.StatusBadRequest || s.called != "" {
			t.Fatalf("revision=%s response=%d", revision, w.Code)
		}
	}
	w := callThreadHTTP(h, http.MethodGet, base+"3", "", "")
	if w.Code != http.StatusOK || s.called != "get" || s.request.WorkItemID != "work" || s.request.OperationRevision != 3 || s.request.ParentConversationID != "main" {
		t.Fatalf("query=%+v response=%d %s", s.request, w.Code, w.Body.String())
	}
	w = callThreadHTTP(New(Services{Chat: &chatFilesStub{}}), http.MethodGet, base+"1", "", "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable=%d", w.Code)
	}
}

func TestProjectDeliveryAndArchiveHTTPUseScopedCommands(t *testing.T) {
	s := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	w := callThreadHTTP(h, http.MethodGet, "project-thread-delivery?workspaceId=w&projectId=p&conversationId=thread-a&deliveryId=d1", "", "")
	if w.Code != http.StatusOK || s.requests[0].Operation != "project.thread.delivery.get" || string(s.requests[0].Value) != `{"deliveryId":"d1"}` {
		t.Fatalf("delivery=%d %s requests=%+v", w.Code, w.Body.String(), s.requests)
	}
	w = callThreadHTTP(h, http.MethodPost, "project-thread-archive", `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","archived":true,"expectedRevision":3}`, "archive-key")
	if w.Code != http.StatusOK || len(s.requests) != 2 || s.requests[1].Operation != "project.thread.archive" || s.requests[1].ExpectedRevision != 3 {
		t.Fatalf("archive=%d %s requests=%+v", w.Code, w.Body.String(), s.requests)
	}
	w = callThreadHTTP(h, http.MethodPost, "project-thread-archive", `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","expectedRevision":0}`, "k")
	if w.Code != http.StatusBadRequest || len(s.requests) != 2 {
		t.Fatalf("invalid archive=%d", w.Code)
	}
}

func TestProjectDeliveryReviewHTTPPreservesExactEvidence(t *testing.T) {
	s := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	body := `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","status":"accepted","note":"已核对该版本","expectedRevision":8,"deliveryId":"d1","deliveryDigest":"sha256","requirementsRevision":3,"executionGeneration":4}`
	w := callThreadHTTP(h, http.MethodPost, "project-thread-review", body, "review-1")
	if w.Code != http.StatusOK || !strings.Contains(string(s.requests[0].Value), `"deliveryId":"d1"`) || !strings.Contains(string(s.requests[0].Value), `"deliveryDigest":"sha256"`) || !strings.Contains(string(s.requests[0].Value), `"requirementsRevision":3`) || !strings.Contains(string(s.requests[0].Value), `"executionGeneration":4`) {
		t.Fatalf("review binding lost: %d %s requests=%+v", w.Code, w.Body.String(), s.requests)
	}
	w = callThreadHTTP(h, http.MethodPost, "project-thread-delivery-capture", `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","deliveryId":"d1"}`, "capture-1")
	if w.Code != http.StatusOK || len(s.requests) != 2 || s.requests[1].Operation != "project.thread.delivery.capture" || s.requests[1].IdempotencyKey != "capture-1" {
		t.Fatalf("capture: %d %s requests=%+v", w.Code, w.Body.String(), s.requests)
	}
}

func TestProjectDispatchHTTPListReturnsEmptyArray(t *testing.T) {
	s := &projectDispatchHTTPStub{chatFilesStub: &chatFilesStub{}}
	w := callThreadHTTP(New(Services{Chat: s}), http.MethodGet, "project-thread-dispatches?workspaceId=w&projectId=p&parentConversationId=main", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"data":[]`) || s.called != "list" || s.actor != "user-1" {
		t.Fatalf("list=%d %s actor=%s", w.Code, w.Body.String(), s.actor)
	}
}

func TestProjectDispatchHTTPFailuresPreserveNoMutation(t *testing.T) {
	s := &projectDispatchHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	for _, path := range []string{"project-thread-dispatch", "project-thread-dispatch-decision", "project-thread-dispatch-cancel"} {
		for _, test := range []struct {
			body, key string
			status    int
		}{{"{", "k", 400}, {`{"workspaceId":"w"}`, "", 400}, {`{"workspaceId":"foreign"}`, "k", 403}} {
			w := callThreadHTTP(h, http.MethodPost, path, test.body, test.key)
			if w.Code != test.status || s.called != "" {
				t.Fatalf("%s code=%d called=%s body=%s", path, w.Code, s.called, w.Body.String())
			}
		}
	}
	s.err = workspaceagent.ErrAgentServerUnavailable
	for _, test := range []struct{ method, path, body string }{
		{http.MethodPost, "project-thread-dispatch", `{"workspaceId":"w"}`},
		{http.MethodGet, "project-thread-dispatch-get?workspaceId=w&projectId=p&parentConversationId=main&workItemId=work&operationRevision=1", ""},
		{http.MethodGet, "project-thread-dispatches?workspaceId=w&projectId=p&parentConversationId=main", ""},
	} {
		w := callThreadHTTP(h, test.method, test.path, test.body, "k")
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s unavailable=%d %s", test.path, w.Code, w.Body.String())
		}
	}
}

func TestProjectDeliveryHTTPFailuresDoNotLoseScope(t *testing.T) {
	for _, services := range []Services{{Chat: &chatFilesStub{}}, {Chat: &threadHTTPStub{chatFilesStub: &chatFilesStub{}, err: workspaceagent.ErrConflict}}} {
		h := New(services)
		for _, test := range []struct{ method, path, body string }{
			{http.MethodGet, "project-thread-delivery?workspaceId=w&projectId=p&conversationId=t", ""},
			{http.MethodPost, "project-thread-delivery-capture", `{"workspaceId":"w","projectId":"p","conversationId":"t","deliveryId":"d"}`},
		} {
			w := callThreadHTTP(h, test.method, test.path, test.body, "k")
			if w.Code != http.StatusServiceUnavailable && w.Code != http.StatusConflict {
				t.Fatalf("%s failure=%d %s", test.path, w.Code, w.Body.String())
			}
		}
	}
	s := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	for _, test := range []struct{ method, path, body string }{
		{http.MethodGet, "project-thread-delivery?workspaceId=w", ""},
		{http.MethodGet, "project-thread-delivery?workspaceId=foreign&projectId=p&conversationId=t", ""},
		{http.MethodPost, "project-thread-delivery-capture", "{"},
		{http.MethodPost, "project-thread-delivery-capture", `{"workspaceId":"w","conversationId":"t"}`},
		{http.MethodPost, "project-thread-archive", "{"},
	} {
		w := callThreadHTTP(h, test.method, test.path, test.body, "k")
		if w.Code != http.StatusBadRequest && w.Code != http.StatusForbidden || len(s.requests) != 0 {
			t.Fatalf("%s mutated=%d status=%d %s", test.path, len(s.requests), w.Code, w.Body.String())
		}
	}
}
