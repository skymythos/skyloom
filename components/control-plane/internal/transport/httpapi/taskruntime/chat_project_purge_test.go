package taskruntime

import (
	"encoding/json"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChatProjectPurgeHTTPConfirmationAndScope(t *testing.T) {
	stub := &projectHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: stub})
	cases := []struct {
		body, key string
		code      int
	}{
		{`{"workspaceId":"w","projectId":"p","confirmName":"归档项目","expectedRevision":7}`, "purge-p-7", 200},
		{`{"workspaceId":"w","projectId":"p","confirmName":"归档项目","expectedRevision":7}`, "", 400},
		{`{"workspaceId":"w","projectId":"p","confirmName":" ","expectedRevision":7}`, "k", 400},
		{`{"workspaceId":"w","projectId":"p","confirmName":"x","expectedRevision":0}`, "k", 400},
		{`{"workspaceId":"other","projectId":"p","confirmName":"x","expectedRevision":7}`, "k", 403},
		{`{"workspaceId":"w","projectId":"p","confirmName":"x","expectedRevision":7,"userId":"other"}`, "k", 400},
	}
	for _, tc := range cases {
		r := authenticatedRequest(http.MethodPost, "/api/v1/chat/projects/purge", []byte(tc.body))
		r.Header.Set("Idempotency-Key", tc.key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("status=%d want=%d body=%s", w.Code, tc.code, w.Body)
		}
	}
	if len(stub.requests) != 1 {
		t.Fatalf("invalid input forwarded %d", len(stub.requests))
	}
	q := stub.requests[0]
	var value api.ProjectPurgeRequest
	if q.Operation != "project.purge" || q.ExpectedRevision != 7 || q.IdempotencyKey != "purge-p-7" || json.Unmarshal(q.Value, &value) != nil || value.ConfirmName != "归档项目" {
		t.Fatalf("request=%+v value=%+v", q, value)
	}
}
