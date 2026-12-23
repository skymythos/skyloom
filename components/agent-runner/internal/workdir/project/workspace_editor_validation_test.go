package project

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

func validParseRequest() workspaceedit.FileEditRequest {
	return workspaceedit.FileEditRequest{
		WorkspaceID: "workspace-1", ConversationID: "chat-1", ClientID: "client-1", RequestID: "request-1",
		GrantID: "grant-1", Fence: 1, Generation: 1, SourceFence: "source-1", Scope: "inputs", Action: "create",
		Path: "new.txt", ContentBase64: base64.StdEncoding.EncodeToString([]byte("payload")),
	}
}

func TestParseFileIntentRejectsMalformedAuthorizationAndPayload(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*workspaceedit.FileEditRequest)
	}{
		{"missing client", func(v *workspaceedit.FileEditRequest) { v.ClientID = "" }},
		{"missing request", func(v *workspaceedit.FileEditRequest) { v.RequestID = "" }},
		{"zero generation", func(v *workspaceedit.FileEditRequest) { v.Generation = 0 }},
		{"missing source fence", func(v *workspaceedit.FileEditRequest) { v.SourceFence = "" }},
		{"unsupported scope", func(v *workspaceedit.FileEditRequest) { v.Scope = "unknown" }},
		{"malformed base64", func(v *workspaceedit.FileEditRequest) { v.ContentBase64 = "%%%" }},
		{"invalid utf8 text", func(v *workspaceedit.FileEditRequest) {
			v.ContentBase64 = base64.StdEncoding.EncodeToString([]byte{0xff})
		}},
		{"nul text", func(v *workspaceedit.FileEditRequest) {
			v.ContentBase64 = base64.StdEncoding.EncodeToString([]byte{'a', 0, 'b'})
		}},
		{"destination on create", func(v *workspaceedit.FileEditRequest) { v.Destination = "other" }},
		{"body on mkdir", func(v *workspaceedit.FileEditRequest) { v.Action = "mkdir" }},
		{"body on delete", func(v *workspaceedit.FileEditRequest) { v.Action = "delete" }},
		{"unsupported action", func(v *workspaceedit.FileEditRequest) { v.Action = "copy" }},
		{"upload project scope", func(v *workspaceedit.FileEditRequest) { v.Action, v.Scope = "upload", "project" }},
		{"upload repositories scope", func(v *workspaceedit.FileEditRequest) { v.Action, v.Scope = "upload", "repositories" }},
		{"upload unknown scope", func(v *workspaceedit.FileEditRequest) { v.Action, v.Scope = "upload", "unknown" }},
		{"rename content", func(v *workspaceedit.FileEditRequest) { v.Action = "rename" }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			value := validParseRequest()
			test.mutate(&value)
			if _, _, err := parseFileIntent(value); err == nil {
				t.Fatal("malformed file intent was accepted")
			}
		})
	}
	oversized := validParseRequest()
	oversized.Action = "upload"
	oversized.ContentBase64 = base64.StdEncoding.EncodeToString(make([]byte, maxSessionFileUpload+1))
	if _, _, err := parseFileIntent(oversized); err == nil {
		t.Fatal("oversized upload intent was accepted")
	}
	oversized.Scope = "artifacts"
	if _, _, err := parseFileIntent(oversized); err == nil {
		t.Fatal("oversized artifact upload intent was accepted")
	}
}

func TestParseFileIntentAcceptsSupportedContentShapes(t *testing.T) {
	t.Parallel()
	cases := []workspaceedit.FileEditRequest{
		func() workspaceedit.FileEditRequest {
			v := validParseRequest()
			v.Action = "write"
			v.Revision = "revision-1"
			return v
		}(),
		func() workspaceedit.FileEditRequest { v := validParseRequest(); v.Action = "upload"; return v }(),
		func() workspaceedit.FileEditRequest {
			v := validParseRequest()
			v.Action, v.Scope = "upload", "artifacts"
			return v
		}(),
		func() workspaceedit.FileEditRequest {
			v := validParseRequest()
			v.Action, v.ContentBase64 = "mkdir", ""
			return v
		}(),
		func() workspaceedit.FileEditRequest {
			v := validParseRequest()
			v.Action, v.ContentBase64 = "delete", ""
			return v
		}(),
		func() workspaceedit.FileEditRequest {
			v := validParseRequest()
			v.Action, v.ContentBase64, v.Destination = "rename", "", "moved.txt"
			return v
		}(),
	}
	for _, value := range cases {
		if _, _, err := parseFileIntent(value); err != nil {
			t.Fatalf("supported action %s rejected: %v", value.Action, err)
		}
	}
}

func TestEditRoutesValidateMethodBodyAndEditorAvailability(t *testing.T) {
	t.Parallel()
	root, handler, _, grant := editTestWorkspace(t)
	_ = root
	wrongMethod := testEditHTTP(t, handler, http.MethodGet, "edit-control/acquire", nil)
	if wrongMethod.Code != http.StatusMethodNotAllowed || wrongMethod.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("method response=%d headers=%v", wrongMethod.Code, wrongMethod.Header())
	}
	badReconcile := testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", map[string]any{"workspaceId": "workspace-1", "extra": true})
	if badReconcile.Code != http.StatusBadRequest {
		t.Fatalf("unknown body field status=%d body=%s", badReconcile.Code, badReconcile.Body.String())
	}
	invalidStatus := testEditHTTP(t, handler, http.MethodGet, "file-edit-status?workspaceId=workspace-1&conversationId=chat-1&clientId=client-1&scope=inputs", nil)
	if invalidStatus.Code != http.StatusBadRequest {
		t.Fatalf("invalid status query=%d %s", invalidStatus.Code, invalidStatus.Body.String())
	}
	_ = grant

	reader := newSessionWorkspaceHandler(t.TempDir(), "user-1")
	prepareSessionWorkspace(t, reader)
	request := authenticatedWorkspaceRequest(http.MethodPost, "/internal/v1/session-workspaces/file-edit")
	request.Body = ioNopBytes(testAuthorizedEditBody(t, validParseRequest(), grant, "request-no-editor"))
	response := httptest.NewRecorder()
	reader.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("read-only handler admitted edit: %d %s", response.Code, response.Body.String())
	}
}

func TestEditErrorMappingPreservesTypedAuthorizationAndIsolationCodes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{&state.WorkspaceEditError{Code: "forbidden"}, http.StatusForbidden, "forbidden"},
		{&state.WorkspaceEditError{Code: "writer_busy"}, http.StatusConflict, "writer_busy"},
		{processes.ErrResumeUnsupported, http.StatusConflict, "resume_unsupported"},
		{errors.New("unknown store failure"), http.StatusServiceUnavailable, "unavailable"},
	}
	for _, test := range cases {
		t.Run(test.code, func(t *testing.T) {
			response := httptest.NewRecorder()
			writeEditError(response, test.err)
			if response.Code != test.status || !strings.Contains(response.Body.String(), `"code":"`+test.code+`"`) {
				t.Fatalf("mapped error=%d %s", response.Code, response.Body.String())
			}
		})
	}
}
