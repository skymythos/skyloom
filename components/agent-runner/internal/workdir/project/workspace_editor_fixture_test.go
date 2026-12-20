package project

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func attachTestEditor(t *testing.T, root string, handler http.Handler) *WorkspaceEditor {
	t.Helper()
	editor, err := OpenWorkspaceEditor(t.Context(), root, 7)
	if err != nil {
		t.Fatal(err)
	}
	handler.(*sessionWorkspaceHandler).editor = editor
	t.Cleanup(func() {
		if err := editor.Close(); err != nil {
			t.Error(err)
		}
	})
	return editor
}

func testEditControl(t *testing.T, handler http.Handler, conversation, client, action string, grant workspaceedit.Control) (*httptest.ResponseRecorder, workspaceedit.Control) {
	t.Helper()
	value := workspaceedit.ControlRequest{WorkspaceID: "workspace-1", ConversationID: conversation, ClientID: client, GrantID: grant.GrantID, Fence: grant.Fence}
	response := testEditHTTP(t, handler, http.MethodPost, "edit-control/"+action, value)
	var result workspaceedit.Control
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
	}
	return response, result
}

func testAcquireEdit(t *testing.T, handler http.Handler, conversation string) workspaceedit.Control {
	t.Helper()
	response := testEditHTTP(t, handler, http.MethodGet, "edit-control?workspaceId=workspace-1&conversationId="+conversation+"&clientId=client-1", nil)
	var grant workspaceedit.Control
	if err := json.Unmarshal(response.Body.Bytes(), &grant); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || grant.State != "ready" {
		t.Fatalf("acquire %d %s", response.Code, response.Body.String())
	}
	return grant
}

func testAuthorizedEditBody(t *testing.T, value any, grant workspaceedit.Control, id string) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["clientId"], fields["requestId"] = "client-1", id
	fields["generation"], fields["sourceFence"] = grant.Generation, grant.SourceFence
	raw, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func testEditHTTP(t *testing.T, handler http.Handler, method, route string, value any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	var err error
	if value != nil {
		raw, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	request := authenticatedWorkspaceRequest(method, "/internal/v1/session-workspaces/"+route)
	request.Body = http.NoBody
	if raw != nil {
		request.Body = ioNopBytes(raw)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func ioNopBytes(raw []byte) io.ReadCloser { return io.NopCloser(bytes.NewReader(raw)) }

func assertEditPhase(t *testing.T, response *httptest.ResponseRecorder, phase, code string) workspaceedit.FileEditResult {
	t.Helper()
	var result workspaceedit.FileEditResult
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Phase != phase || result.Code != code {
		t.Fatalf("receipt expected %s/%s, got %d %s", phase, code, response.Code, response.Body.String())
	}
	return result
}
