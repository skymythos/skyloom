package agentshttp

import (
	"context"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type toolReadStore struct {
	agentsservice.Store
	run   automation.Run
	reads int
}

func (s *toolReadStore) GetRun(_ context.Context, workspace, id string) (automation.Run, error) {
	if workspace != s.run.WorkspaceID || id != s.run.ID {
		return automation.Run{}, agentsservice.ErrNotFound
	}
	return s.run, nil
}
func (s *toolReadStore) ToolCursor(context.Context, string, string, uint64) (uint64, error) {
	return 0, nil
}
func (s *toolReadStore) SaveToolCalls(context.Context, automation.Run, []automation.ToolCall) error {
	return nil
}
func (s *toolReadStore) ListToolCalls(context.Context, string, string, string, string, int64) (automation.ToolCallPage, error) {
	return automation.ToolCallPage{Items: []automation.ToolCall{{ID: strings.Repeat("a", 64), Name: "bash", Status: "completed"}}}, nil
}
func (s *toolReadStore) ReadToolCall(context.Context, string, string, string, string) (automation.ToolCall, error) {
	s.reads++
	return automation.ToolCall{Input: &automation.ToolContent{Text: "private input"}}, nil
}

// 同一 Run 的元数据可读，正文必须显式 reveal 且为发起人；越权路径不能触及正文存储。
func TestToolCallsHTTPAuthorizationAndExplicitReveal(t *testing.T) {
	member := workspaceMember()
	store := &toolReadStore{run: automation.Run{ID: "run", WorkspaceID: "w", CreatedBy: member.SubjectID, TraceVersion: 1, Status: "succeeded"}}
	h := Handler{Service: &agentsservice.Service{Store: store}}
	response := serveRead(h, "GET", "/api/v1/cowork/run-tools?workspaceId=w&runId=run", "", member)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"contentAllowed":true`) || strings.Contains(response.Body.String(), "private input") {
		t.Fatal(response.Code, response.Body.String())
	}
	body := `{"workspaceId":"w","runId":"run","callId":"` + strings.Repeat("a", 64) + `","reveal":true}`
	response = serveRead(h, "POST", "/api/v1/cowork/run-tool-content", body, member)
	if response.Code != 200 || store.reads != 1 || !strings.Contains(response.Body.String(), "private input") {
		t.Fatal(response.Code, response.Body.String())
	}
	other := member
	other.SubjectID = "other"
	for _, test := range []struct {
		body   string
		status int
	}{
		{strings.Replace(body, `"reveal":true`, `"reveal":false`, 1), 400},
		{"{", 400},
	} {
		response = serveRead(h, "POST", "/api/v1/cowork/run-tool-content", test.body, member)
		if response.Code != test.status {
			t.Fatal(response.Code)
		}
	}
	response = serveRead(h, "POST", "/api/v1/cowork/run-tool-content", body, other)
	if response.Code != 403 || store.reads != 1 {
		t.Fatal(response.Code, store.reads)
	}
	response = serveRead(h, "GET", "/api/v1/cowork/run-tools?workspaceId=w&runId=other", "", member)
	if response.Code != 404 {
		t.Fatal(response.Code)
	}
}
