package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type instructionHTTPStub struct {
	*chatFilesStub
	calls int
}

func (s *instructionHTTPStub) PreviewInstructions(_ context.Context, p iam.Principal, w, c, project string) (*workspaceagent.InstructionSnapshot, error) {
	s.calls++
	if p.SubjectID != "user-1" || w != "w" || c != "c" || project != "p" {
		return nil, workspaceagent.ErrInvalid
	}
	return &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "system_skill", Content: "use skill", Files: []api.InstructionFile{{Path: "secret-file", Content: []byte("bundle-content")}}}}}, nil
}
func TestInstructionPreviewAuthorizesAndProjectsWithoutBundleFiles(t *testing.T) {
	stub := &instructionHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: stub})
	for _, tc := range []struct {
		query  string
		status int
	}{{"workspaceId=w&conversationId=c&projectId=p", 200}, {"workspaceId=other&conversationId=c&projectId=p", 403}, {"workspaceId=w&userId=someone", 400}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodGet, "/api/v1/chat/instructions-preview?"+tc.query, nil))
		if w.Code != tc.status {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "files") || strings.Contains(w.Body.String(), "secret-file") {
			t.Fatal("preview exposes whole file payload")
		}
	}
	if stub.calls != 1 {
		t.Fatalf("unauthorized input reached service: %d", stub.calls)
	}
}
