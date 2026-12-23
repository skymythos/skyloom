package conversationworkspace

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFileEditPreservesConflictAndPrincipalAtRuntimeBoundary(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "POST" || r.URL.Path != "/internal/v1/session-workspaces/file-edit" || r.Header.Get("X-Forwarded-User") != "user-1" || r.Header.Get("X-Fusion-Runtime-Generation") != "7" {
			t.Error("runtime authority missing")
		}
		var value FileEditRequest
		if json.NewDecoder(r.Body).Decode(&value) != nil || value.Revision != "old" || value.Path != "file.ts" {
			t.Error("edit fields lost")
		}
		w.WriteHeader(http.StatusConflict)
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	value := FileEditRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", Scope: string(ScopeInputs), Action: "write", Path: "file.ts", Revision: "old", ContentBase64: "YQ==", ClientID: "client-1", RequestID: "request-1", Generation: 7, SourceFence: "fence-1"}
	if _, err := service.EditFile(t.Context(), memberPrincipal(), value); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	value.WorkspaceID = "workspace-2"
	if _, err := service.EditFile(t.Context(), memberPrincipal(), value); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("unauthorized request reached runtime")
	}
}

func TestFileUploadAllowsBinaryInputsAndArtifactsAndKeepsTextEditLimit(t *testing.T) {
	binary := bytes.Repeat([]byte{0, 0xff, 0x7f, 0x01}, (1<<20)/4)
	calls := 0
	var scopes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var value FileEditRequest
		if err := json.NewDecoder(r.Body).Decode(&value); err != nil || value.Action != "upload" || value.ContentBase64 != base64.StdEncoding.EncodeToString(binary) {
			t.Fatalf("unexpected upload request: %#v err=%v", value, err)
		}
		scopes = append(scopes, value.Scope)
		if err := json.NewEncoder(w).Encode(FileEditResult{RequestID: value.RequestID, Phase: "completed", Path: "binary.dat", Revision: "next"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	service := newTestService(t, server.URL)
	request := FileEditRequest{WorkspaceID: "workspace-1", ConversationID: "conversation-1", Scope: string(ScopeInputs), Action: "upload", Path: "binary.dat", ContentBase64: base64.StdEncoding.EncodeToString(binary), ClientID: "client-1", RequestID: "request-1", Generation: 7, SourceFence: "fence-1"}
	if result, err := service.EditFile(t.Context(), memberPrincipal(), request); err != nil || result.Revision != "next" {
		t.Fatalf("upload result=%#v err=%v", result, err)
	}
	request.Scope = string(ScopeArtifacts)
	request.RequestID = "request-2"
	if result, err := service.EditFile(t.Context(), memberPrincipal(), request); err != nil || result.Revision != "next" {
		t.Fatalf("artifact upload result=%#v err=%v", result, err)
	}
	for _, scope := range []Scope{ScopeProject, ScopeRepositories, "unknown"} {
		request.Scope = string(scope)
		if _, err := service.EditFile(t.Context(), memberPrincipal(), request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("upload scope %q err=%v", scope, err)
		}
	}
	request.Scope, request.Action = string(ScopeInputs), "write"
	if _, err := service.EditFile(t.Context(), memberPrincipal(), request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("large text edit err=%v", err)
	}
	request.Scope, request.Action = string(ScopeArtifacts), "upload"
	request.ContentBase64 = base64.StdEncoding.EncodeToString(make([]byte, MaxFileUploadBytes+1))
	if _, err := service.EditFile(t.Context(), memberPrincipal(), request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversize upload err=%v", err)
	}
	if calls != 2 || len(scopes) != 2 || scopes[0] != string(ScopeInputs) || scopes[1] != string(ScopeArtifacts) {
		t.Fatalf("runtime calls=%d scopes=%v, want inputs and artifacts", calls, scopes)
	}
}
