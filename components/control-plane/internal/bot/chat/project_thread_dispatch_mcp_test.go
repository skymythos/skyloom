package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectDispatchMCPReportsRepositoryRejectionAndAllowsCorrection(t *testing.T) {
	f, store, repo, _ := dispatchRecoveryFixture(t)
	repo.missingThread = true
	repo.project.Repositories = []api.RepositoryBinding{{Directory: "repo-id/skills"}}
	tools, _, err := f.app.ProjectThreadToolsForTest(t.Context(), f.principal, f.turn)
	if err != nil {
		t.Fatal(err)
	}
	session, err := platformmcp.NewSession(t.Context(), f.turn.ID, f.turn.WorkspaceID, tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	input := `{"workItemId":"work","operationRevision":1,"objective":"审查","acceptanceCriteria":["证据"],"repositories":["repo-id"]}`
	output, err := session.CallTool(t.Context(), "project_thread_dispatch__v1", json.RawMessage(input))
	if err != nil {
		t.Fatalf("repository rejection was hidden by MCP: %v", err)
	}
	var result struct {
		Status                string   `json:"status"`
		Code                  string   `json:"code"`
		AvailableRepositories []string `json:"availableRepositories"`
	}
	if json.Unmarshal(output, &result) != nil || result.Status != "rejected" || result.Code != "invalid_repository_selection" || strings.Join(result.AvailableRepositories, ",") != "repo-id/skills" || len(store.Records) != 0 {
		t.Fatalf("not an actionable zero-write rejection: %s", output)
	}
	output, err = session.CallTool(t.Context(), "project_thread_dispatch__v1", json.RawMessage(strings.Replace(input, `"repo-id"`, `"repo-id/skills"`, 1)))
	var op workspaceagent.ProjectThreadDispatchOperation
	if err != nil || json.Unmarshal(output, &op) != nil || op.Phase != "pending_capacity" || len(store.Records) != 1 {
		t.Fatalf("corrected work could not be dispatched: %s err=%v", output, err)
	}
	(*f.app.DispatchesPtrForTest()) = nil
	_, err = session.CallTool(t.Context(), "project_thread_dispatch__v1", json.RawMessage(input))
	if !errors.Is(err, platformmcp.ErrToolCall) {
		t.Fatalf("non-repository dispatch error was reported as a business result: %v", err)
	}
	// 非仓库参数错误仍走原有脱敏边界，不把内部故障文本交给模型。
	repo.failure = errors.New("private-diagnostic-token")
	_, err = session.CallTool(t.Context(), "project_thread_dispatch__v1", json.RawMessage(input))
	if !errors.Is(err, platformmcp.ErrToolCall) || strings.Contains(err.Error(), "private-diagnostic-token") {
		t.Fatalf("internal failure escaped MCP sanitization: %v", err)
	}
}
