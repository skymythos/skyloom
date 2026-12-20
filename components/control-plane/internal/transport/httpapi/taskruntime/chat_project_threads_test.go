package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadHTTPStub struct {
	*chatFilesStub
	requests []api.Request
	err      error
	result   json.RawMessage
}

func (s *threadHTTPStub) ProjectOperation(_ context.Context, p iam.Principal, q api.Request) (json.RawMessage, error) {
	if p.SubjectID != "user-1" {
		return nil, workspaceagent.ErrForbidden
	}
	s.requests = append(s.requests, q)
	if s.err != nil {
		return nil, s.err
	}
	if s.result != nil {
		return s.result, nil
	}
	if q.Operation == "project.thread.list" {
		return json.RawMessage(`[{"id":"thread-a","state":"active","activeTurnCount":1}]`), nil
	}
	return json.RawMessage(`{"id":"thread-a","state":"active","activeTurnCount":1}`), nil
}

func callThreadHTTP(handler *Handler, method, path, value, key string) *httptest.ResponseRecorder {
	r := authenticatedRequest(method, "/api/v1/chat/"+path, []byte(value))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestThreadHTTPCreateUsesOwnerScopedIdempotentIdentity(t *testing.T) {
	stub := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	input := `{"workspaceId":"w","projectId":"p","parentConversationId":"main","title":"调研","objective":"核对需求","repositories":[],"runtimeId":"claude","modelRef":{"gatewayId":"personal","model":"review"}}`
	for range 2 {
		w := callThreadHTTP(handler, http.MethodPost, "project-thread-create", input, "same")
		if w.Code != http.StatusOK {
			t.Fatalf("create %d %s", w.Code, w.Body.String())
		}
	}
	first, second := stub.requests[0], stub.requests[1]
	if first.ConversationID != second.ConversationID || first.ConversationID != workspaceagent.ThreadResourceID("user-1", "w", "p", "same") || first.Operation != "project.thread.create" {
		t.Fatalf("identity %#v %#v", first, second)
	}
	var value api.ThreadCreate
	if json.Unmarshal(first.Value, &value) != nil || value.ParentConversationID != "main" || value.Title != "调研" || value.Objective != "核对需求" || len(value.Repositories) != 0 {
		t.Fatalf("value %s", first.Value)
	}
	if value.RuntimeID != "claude" || value.ModelRef == nil || value.ModelRef.GatewayID != "personal" || value.ModelRef.Model != "review" {
		t.Fatalf("execution selection was lost: %s", first.Value)
	}
	if first.ConversationID == workspaceagent.ProjectResourceID("user-1", "w", "p", "same") || first.ConversationID == workspaceagent.ThreadResourceID("user-2", "w", "p", "same") {
		t.Fatal("身份域没有隔离")
	}
}

func TestThreadHTTPRejectsInvalidCreateBeforeForwarding(t *testing.T) {
	stub := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	valid := `{"workspaceId":"w","projectId":"p","parentConversationId":"main","title":"调研","objective":"核对需求","repositories":[]}`
	cases := []struct {
		body, key string
		status    int
	}{
		{valid, "", http.StatusBadRequest},
		{strings.Replace(valid, `"repositories":[]`, `"repositories":null`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `,"repositories":[]`, ``, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"repositories":[]`, `"repositories":[`+strings.TrimSuffix(strings.Repeat(`"repo",`, 21), ",")+`]`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"核对需求"`, `"`+strings.Repeat("x", 32<<10+1)+`"`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"w"`, `"other"`, 1), "k", http.StatusForbidden},
		{strings.Replace(valid, `"p"`, `""`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"main"`, `""`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"调研"`, `" "`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"核对需求"`, `" "`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"title":"调研"`, `"title":"`+strings.Repeat("字", 161)+`"`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"repositories":[]`, `"repositories":[],"userId":"victim"`, 1), "k", http.StatusBadRequest},
		{strings.Replace(valid, `"repositories":[]`, `"repositories":[],"rootPath":"/outside"`, 1), "k", http.StatusBadRequest},
	}
	for _, test := range cases {
		w := callThreadHTTP(handler, http.MethodPost, "project-thread-create", test.body, test.key)
		if w.Code != test.status {
			t.Fatalf("body %s: %d %s", test.body, w.Code, w.Body.String())
		}
	}
	if len(stub.requests) != 0 {
		t.Fatal("无效或未授权输入已转发")
	}
}

func TestThreadHTTPQueriesPreserveScopeAndEnvelope(t *testing.T) {
	stub := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	list := callThreadHTTP(handler, http.MethodGet, "project-threads?workspaceId=w&projectId=p", "", "")
	var envelope struct {
		Data []struct {
			ID              string
			ActiveTurnCount int
		}
		Total int
	}
	if list.Code != 200 || json.Unmarshal(list.Body.Bytes(), &envelope) != nil || envelope.Total != 1 || len(envelope.Data) != 1 || envelope.Data[0].ActiveTurnCount != 1 {
		t.Fatalf("list %s", list.Body.String())
	}
	get := callThreadHTTP(handler, http.MethodGet, "project-thread?workspaceId=w&projectId=p&conversationId=thread-a", "", "")
	if get.Code != 200 || stub.requests[1].ConversationID != "thread-a" || stub.requests[1].ProjectID != "p" || stub.requests[1].Operation != "project.thread.get" {
		t.Fatalf("get %s %#v", get.Body.String(), stub.requests)
	}
	for _, path := range []string{"project-threads?workspaceId=w", "project-thread?workspaceId=w&projectId=p", "project-threads?workspaceId=other&projectId=p"} {
		w := callThreadHTTP(handler, http.MethodGet, path, "", "")
		if w.Code != http.StatusBadRequest && w.Code != http.StatusForbidden {
			t.Fatalf("scope %s %d", path, w.Code)
		}
	}
	if len(stub.requests) != 2 {
		t.Fatal("越界查询被转发")
	}
}

func TestThreadHTTPCommandsPreserveRevisionAndExplicitConsent(t *testing.T) {
	stub := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	cases := []struct {
		path, body, operation string
		revision              uint64
	}{
		{"project-main-bind", `{"workspaceId":"w","projectId":"p","conversationId":"main"}`, "project.main.bind", 0},
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","status":"accepted","note":"已核对变更","expectedRevision":4}`, "project.thread.review", 4},
		{"project-thread-cleanup", `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","discardChanges":true,"expectedRevision":5}`, "project.thread.cleanup", 5},
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","status":"accepted","note":"","expectedRevision":6}`, "project.thread.review", 6},
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"thread-a","status":"accepted","expectedRevision":7}`, "project.thread.review", 7},
	}
	for _, test := range cases {
		w := callThreadHTTP(handler, http.MethodPost, test.path, test.body, "command-key")
		if w.Code != 200 {
			t.Fatalf("%s %d %s", test.path, w.Code, w.Body.String())
		}
		q := stub.requests[len(stub.requests)-1]
		if q.Operation != test.operation || q.ExpectedRevision != test.revision || q.IdempotencyKey != "command-key" {
			t.Fatalf("request %#v", q)
		}
	}
	var cleanup struct {
		DiscardChanges   bool
		ExpectedRevision uint64
	}
	if json.Unmarshal(stub.requests[2].Value, &cleanup) != nil || !cleanup.DiscardChanges || cleanup.ExpectedRevision != 5 {
		t.Fatal("显式清理授权未进入RPC")
	}
}

func TestThreadHTTPRejectsCommandInjectionAndInvalidReview(t *testing.T) {
	stub := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	cases := []struct{ path, body string }{
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"t","status":"running","expectedRevision":1}`},
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"t","status":"rejected","note":"   ","expectedRevision":1}`},
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"t","status":"rejected","expectedRevision":1}`},
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"t","status":"accepted","expectedRevision":0}`},
		{"project-thread-review", `{"workspaceId":"w","projectId":"p","conversationId":"","status":"accepted","expectedRevision":1}`},
		{"project-thread-cleanup", `{"workspaceId":"w","projectId":"p","conversationId":"t","expectedRevision":0}`},
		{"project-thread-cleanup", `{"workspaceId":"w","projectId":"p","conversationId":"t","expectedRevision":1,"rootPath":"/outside"}`},
		{"project-main-bind", `{"workspaceId":"w","projectId":"p","conversationId":""}`},
		{"project-main-bind", `{"workspaceId":"w","projectId":"p","conversationId":"main","operation":"project.delete"}`},
	}
	for _, test := range cases {
		w := callThreadHTTP(handler, http.MethodPost, test.path, test.body, "k")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s %d %s", test.path, w.Code, w.Body.String())
		}
	}
	if len(stub.requests) != 0 {
		t.Fatal("非法操作已转发")
	}
}

func TestThreadHTTPFailureDoesNotBecomeSuccessfulEmptyData(t *testing.T) {
	stub := &threadHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	for _, test := range []struct {
		err    error
		status int
		code   string
	}{
		{workspaceagent.ErrNotFound, 404, "chat.not_found"},
		{workspaceagent.ErrForbidden, 403, "chat.forbidden"},
		{workspaceagent.ErrConflict, 409, "chat.conflict"},
		{workspaceagent.ErrAgentServerUnavailable, 503, "chat.agent_server_unavailable"},
	} {
		stub.err = test.err
		w := callThreadHTTP(handler, http.MethodPost, "project-thread-cleanup", `{"workspaceId":"w","projectId":"p","conversationId":"t","discardChanges":false,"expectedRevision":1}`, "k")
		var envelope struct{ Code string }
		if w.Code != test.status || json.Unmarshal(w.Body.Bytes(), &envelope) != nil || envelope.Code != test.code {
			t.Fatalf("%v: %d %s", test.err, w.Code, w.Body.String())
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/chat/project-threads?workspaceId=w&projectId=p", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, request)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", w.Code, w.Body.String())
	}
}

func TestThreadHTTPUnavailableServiceAndMalformedCommands(t *testing.T) {
	for _, services := range []Services{{}, {Chat: &chatFilesStub{}}} {
		handler := New(services)
		list := callThreadHTTP(handler, http.MethodGet, "project-threads?workspaceId=w&projectId=p", "", "")
		if list.Code != http.StatusServiceUnavailable {
			t.Fatalf("list %d %s", list.Code, list.Body.String())
		}
		bind := callThreadHTTP(handler, http.MethodPost, "project-main-bind", `{"workspaceId":"w","projectId":"p","conversationId":"main"}`, "k")
		if bind.Code != http.StatusServiceUnavailable {
			t.Fatalf("bind %d %s", bind.Code, bind.Body.String())
		}
	}
	handler := New(Services{Chat: &threadHTTPStub{chatFilesStub: &chatFilesStub{}}})
	for _, path := range []string{"project-main-bind", "project-thread-create", "project-thread-review", "project-thread-cleanup"} {
		w := callThreadHTTP(handler, http.MethodPost, path, `{`, "k")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestThreadHTTPListRejectsUpstreamFailureAndMalformedShape(t *testing.T) {
	for _, test := range []struct {
		result string
		err    error
		status int
	}{
		{result: `null`, status: http.StatusOK},
		{result: `{}`, status: http.StatusServiceUnavailable},
		{result: `[`, status: http.StatusServiceUnavailable},
		{err: workspaceagent.ErrNotFound, status: http.StatusNotFound},
		{err: workspaceagent.ErrAgentServerUnavailable, status: http.StatusServiceUnavailable},
	} {
		stub := &threadHTTPStub{chatFilesStub: &chatFilesStub{}, result: json.RawMessage(test.result), err: test.err}
		w := callThreadHTTP(New(Services{Chat: stub}), http.MethodGet, "project-threads?workspaceId=w&projectId=p", "", "")
		if w.Code != test.status {
			t.Fatalf("result %q error %v: %d %s", test.result, test.err, w.Code, w.Body.String())
		}
		if test.status == http.StatusOK && !strings.Contains(w.Body.String(), `"data":[]`) {
			t.Fatalf("empty list was not an array: %s", w.Body.String())
		}
	}
}

func TestChatProjectHTTPRepositoryGroupKindIsImmutable(t *testing.T) {
	stub := &projectHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	for _, kind := range []string{"project", "repository"} {
		w := callThreadHTTP(handler, http.MethodPost, "projects/create", `{"workspaceId":"w","name":"研发范围","kind":"`+kind+`"}`, "create-"+kind)
		if w.Code != http.StatusOK {
			t.Fatalf("create %s %d %s", kind, w.Code, w.Body.String())
		}
		var project api.Project
		if json.Unmarshal(stub.requests[len(stub.requests)-1].Value, &project) != nil || project.Kind != kind {
			t.Fatalf("kind %s", stub.requests[len(stub.requests)-1].Value)
		}
	}
	for _, test := range []struct{ path, value string }{
		{"projects/create", `{"workspaceId":"w","name":"项目","kind":"thread"}`},
		{"projects/update", `{"workspaceId":"w","projectId":"p","name":"项目","instructions":"","archived":false,"expectedRevision":1,"kind":"repository"}`},
		{"projects/create", `{"workspaceId":"w","name":"项目","mainConversationId":"foreign"}`},
	} {
		w := callThreadHTTP(handler, http.MethodPost, test.path, test.value, "invalid")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s %d %s", test.path, w.Code, w.Body.String())
		}
	}
	if len(stub.requests) != 2 {
		t.Fatal("不可变字段被透传")
	}
}
