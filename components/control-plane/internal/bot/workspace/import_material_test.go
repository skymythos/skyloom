package conversationworkspace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

func TestImportMaterialUsesInternalOwnerRoute(t *testing.T) {
	calls := 0
	reply := `{"path":"inputs/group-materials/input/file.pdf","contentDigest":"digest","state":"created"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/internal/v1/session-workspaces/material-import" || r.Header.Get("X-Forwarded-User") != "user-1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Error("missing authority")
		}
		_, _ = w.Write([]byte(reply))
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	q := material.ImportRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1"}
	if result, err := service.ImportMaterial(t.Context(), memberPrincipal(), q); err != nil || result.State != "created" {
		t.Fatal(result, err)
	}
	reply = `{}`
	if _, err := service.ImportMaterial(t.Context(), memberPrincipal(), q); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	q.WorkspaceID = "foreign"
	if _, err := service.ImportMaterial(t.Context(), memberPrincipal(), q); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	q.WorkspaceID = "workspace-1"
	q.ContentBase64 = strings.Repeat("a", MaxFileUploadBase64Length+1)
	if _, err := service.ImportMaterial(t.Context(), memberPrincipal(), q); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestPrepareForkSendsSourceConversationIDAndChecksAuthorization(t *testing.T) {
	var seen map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/session-workspaces/prepare" || r.Method != http.MethodPost {
			t.Errorf("unexpected route: %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &seen)
		_, _ = w.Write([]byte(`{"schemaVersion":1,"path":"/workspace/sessions/workspace-1/conv-fork"}`))
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	binding, err := service.PrepareFork(t.Context(), memberPrincipal(), "workspace-1", "conv-fork", "conv-src")
	if err != nil {
		t.Fatal(err)
	}
	if seen["workspaceId"] != "workspace-1" || seen["conversationId"] != "conv-fork" || seen["sourceConversationId"] != "conv-src" {
		t.Fatalf("prepare fork body = %#v", seen)
	}
	if binding.Path != "/workspace/sessions/workspace-1/conv-fork" || binding.EnvironmentGeneration != 7 {
		t.Fatalf("prepare fork binding = %#v", binding)
	}
	if _, err := service.PrepareFork(t.Context(), memberPrincipal(), "foreign", "conv-fork", "conv-src"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign workspace err = %v, want ErrForbidden", err)
	}
}
