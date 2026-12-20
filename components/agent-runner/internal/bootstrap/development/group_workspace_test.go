package development

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	edit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func groupWorkspaceRequest(host *groupHost, user, method, route, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/internal/v1/session-workspaces/"+route, strings.NewReader(body))
	request.Header.Set("X-Fusion-Group-Id", "group-a")
	request.Header.Set("X-Forwarded-User", user)
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	result := httptest.NewRecorder()
	host.serveHTTP(result, request)
	return result
}

func TestGroupWorkspaceScopedGETAndPOSTShareEditor(t *testing.T) {
	t.Parallel()
	host := newTestGroupHost(t)
	for _, user := range []string{"alice", "bob"} {
		response := groupWorkspaceRequest(host, user, http.MethodPost, "prepare", `{"workspaceId":"workspace","conversationId":"conversation"}`)
		if response.Code != 200 {
			t.Fatalf("prepare: %d %s", response.Code, response.Body.String())
		}
	}
	response := groupWorkspaceRequest(host, "alice", http.MethodGet, "edit-control?workspaceId=workspace&conversationId=conversation&clientId=client", "")
	var control edit.Control
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &control) != nil || control.State != "ready" {
		t.Fatalf("control: %d %s", response.Code, response.Body.String())
	}
	body, _ := json.Marshal(edit.FileEditRequest{WorkspaceID: "workspace", ConversationID: "conversation", Scope: "inputs", Action: "create", Path: "shared.txt", ContentBase64: "c2hhcmVk", ClientID: "client", RequestID: "create-shared", Generation: control.Generation, SourceFence: control.SourceFence})
	response = groupWorkspaceRequest(host, "alice", http.MethodPost, "file-edit", string(body))
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"phase":"completed"`) {
		t.Fatalf("write: %d %s", response.Code, response.Body.String())
	}
	response = groupWorkspaceRequest(host, "bob", http.MethodGet, "files?workspaceId=workspace&conversationId=conversation&scope=inputs", "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), "shared.txt") {
		t.Fatalf("read: %d %s", response.Code, response.Body.String())
	}
	response = groupWorkspaceRequest(host, "bob", http.MethodGet, "file?workspaceId=workspace&conversationId=conversation&scope=inputs&path=shared.txt&offset=0&limit=100", "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), "c2hhcmVk") {
		t.Fatalf("content: %d %s", response.Code, response.Body.String())
	}
}
