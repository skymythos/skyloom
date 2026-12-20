package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type stubAgentRuns struct {
	runs       []automation.Run
	err        error
	waits      []agentsservice.Wait
	waitErr    error
	resolveErr error
	decisions  *[]string
}

func (s stubAgentRuns) ListWaits(_ context.Context, p iam.Principal, workspace string) ([]agentsservice.Wait, error) {
	if !p.CanAccessWorkspace(workspace) {
		return nil, agentsservice.ErrForbidden
	}
	return s.waits, s.waitErr
}

func (s stubAgentRuns) ResolveWait(_ context.Context, _ iam.Principal, _, id, decision string) (agentsservice.Wait, error) {
	if s.decisions != nil {
		*s.decisions = append(*s.decisions, decision+":"+id)
	}
	return agentsservice.Wait{ID: id}, s.resolveErr
}

func (s stubAgentRuns) ListRuns(_ context.Context, p iam.Principal, workspace string) ([]automation.Run, error) {
	if !p.CanAccessWorkspace(workspace) {
		return nil, agentsservice.ErrForbidden
	}
	return s.runs, s.err
}

func (s stubAgentRuns) GetRun(_ context.Context, p iam.Principal, workspace, id string) (automation.Run, error) {
	if !p.CanAccessWorkspace(workspace) {
		return automation.Run{}, agentsservice.ErrForbidden
	}
	for _, run := range s.runs {
		if run.ID == id && run.WorkspaceID == workspace {
			return run, s.err
		}
	}
	return automation.Run{}, agentsservice.ErrNotFound
}

func newLarkAgentsBackend(t *testing.T, runs ...automation.Run) (*larkPlatformBackend, botchannel.Actor, botchannel.Session) {
	t.Helper()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{},
		AgentRuns: stubAgentRuns{runs: runs}, Now: func() time.Time { return time.Unix(20, 0).UTC() },
	}}
	return backend, botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}
}

func larkAgentsRun(workspace string) automation.Run {
	return automation.Run{
		ID: "run-1", WorkspaceID: workspace, DefinitionID: "flow-1", DefinitionName: "日报", Revision: 3, Status: "running",
		CreatedAt: time.Date(2026, 10, 8, 9, 30, 0, 0, time.UTC),
		Nodes: []automation.NodeResult{
			{ID: "collect", Status: automation.NodeSucceeded, Output: map[string]any{"count": 2}},
			{ID: "write", Status: "running"},
		},
	}
}

func TestLarkAgentsModeListsAndSelectsRun(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{larkAgentsRun(session.WorkspaceID)}}
	listed, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "automations"})
	if err != nil || !strings.Contains(listed.Text, "run-1 — 日报 — 执行中 — "+larkDisplayTime(larkAgentsRun("").CreatedAt, time.Local)) || listed.Session.Mode == larkModeFusionAgents {
		t.Fatalf("list runs = %#v, %v", listed, err)
	}
	session.ConversationID = "old-conversation"
	selected, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "automations", Args: []string{"run-1"}})
	execution := selected.Session.LastExecution
	if err != nil || selected.Session.Mode != larkModeFusionAgents || selected.Session.ConversationID != "" || execution == nil || execution.Kind != larkExecutionAgentRun || execution.ID != "run-1" {
		t.Fatalf("select run = %#v, %v", selected, err)
	}
	missing, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "automations", Args: []string{"run-x"}})
	if err != nil || !strings.Contains(missing.Text, "未找到") || missing.Session.Mode == larkModeFusionAgents {
		t.Fatalf("select missing run = %#v, %v", missing, err)
	}
}

func TestLarkAgentsModeReportsStatusAndResult(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	run := larkAgentsRun(session.WorkspaceID)
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}}
	session.Mode = larkModeFusionAgents
	session.LastExecution = &botchannel.Execution{Kind: larkExecutionAgentRun, ID: run.ID, WorkspaceID: run.WorkspaceID}
	for _, input := range []botchannel.Input{{Command: "status"}, {Text: "进度如何？"}} {
		status, err := backend.Process(t.Context(), actor, session, input)
		if err != nil || !strings.Contains(status.Text, "运行 run-1：执行中") || !strings.Contains(status.Text, "- write：执行中") {
			t.Fatalf("status(%#v) = %#v, %v", input, status, err)
		}
	}
	partial, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "result"})
	if err != nil || !strings.Contains(partial.Text, "【collect】") || !strings.Contains(partial.Text, `"count": 2`) || !strings.Contains(partial.Text, "尚未结束") {
		t.Fatalf("partial result = %#v, %v", partial, err)
	}
	run.Status, run.Failure, run.Nodes = "failed", "节点 write 超时", run.Nodes[:1]
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}}
	final, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "result"})
	if err != nil || !strings.Contains(final.Text, "已失败") || !strings.Contains(final.Text, "失败原因：节点 write 超时") || strings.Contains(final.Text, "尚未结束") {
		t.Fatalf("final result = %#v, %v", final, err)
	}
}

func TestLarkAgentsModeKeepsWritesInConsole(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	session.Mode = larkModeFusionAgents
	session.LastExecution = &botchannel.Execution{Kind: larkExecutionAgentRun, ID: "run-1", WorkspaceID: session.WorkspaceID}
	for _, command := range []string{"run", "cancel", "retry"} {
		result, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: command})
		if err != nil || !strings.Contains(result.Text, "/automation") || result.Session.LastExecution.ID != "run-1" {
			t.Fatalf("Process(%s) = %#v, %v", command, result, err)
		}
	}
	for _, command := range []string{"project", "new", "clear", "skill-load", "skill-unload"} {
		result, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: command})
		if err != nil || !strings.Contains(result.Text, "Automations 模式") {
			t.Fatalf("Process(%s) = %#v, %v", command, result, err)
		}
	}
	escaped, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "assistant"})
	if err != nil || escaped.Session.Mode != larkModeAssistant || escaped.Session.LastExecution != nil {
		t.Fatalf("assistant escape = %#v, %v", escaped, err)
	}
}

func TestLarkAgentsModeRequiresSelectionAndAccess(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	session.Mode = larkModeFusionAgents
	empty, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "result"})
	if err != nil || !strings.Contains(empty.Text, "没有选中的运行") {
		t.Fatalf("result without run = %#v, %v", empty, err)
	}
	none, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "automations"})
	if err != nil || !strings.Contains(none.Text, "没有 Automations 运行") {
		t.Fatalf("empty list = %#v, %v", none, err)
	}
	session.LastExecution = &botchannel.Execution{Kind: larkExecutionAgentRun, ID: "run-1", WorkspaceID: "revoked"}
	if _, err = backend.Process(t.Context(), actor, session, botchannel.Input{Command: "status"}); !errors.Is(err, botchannel.ErrUnauthorized) {
		t.Fatalf("status after revocation error = %v", err)
	}
	backend.AgentRuns = nil
	disabled, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "automations"})
	if err != nil || !strings.Contains(disabled.Text, "未启用") {
		t.Fatalf("disabled = %#v, %v", disabled, err)
	}
	session.WorkspaceID = ""
	noWorkspace, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "automations"})
	if err != nil || !strings.Contains(noWorkspace.Text, "Workspace") {
		t.Fatalf("no workspace = %#v, %v", noWorkspace, err)
	}
}

func TestLarkAgentRunBridgeReportsUnavailableUntilBound(t *testing.T) {
	t.Parallel()
	var bridge *larkAgentRunBridge
	if _, err := bridge.ListRuns(t.Context(), iam.Principal{}, "w"); !errors.Is(err, agentsservice.ErrUnavailable) {
		t.Fatalf("ListRuns() error = %v", err)
	}
	if _, err := (&larkAgentRunBridge{}).GetRun(t.Context(), iam.Principal{}, "w", "run-1"); !errors.Is(err, agentsservice.ErrUnavailable) {
		t.Fatalf("GetRun() error = %v", err)
	}
	principal := iam.Principal{SubjectID: "user", WorkspaceIDs: []string{"w"}}
	bound := &larkAgentRunBridge{service: &agentsservice.Service{}}
	if _, err := bound.ListRuns(t.Context(), principal, "w"); !errors.Is(err, agentsservice.ErrUnavailable) {
		t.Fatalf("bound ListRuns() error = %v", err)
	}
	if _, err := bound.GetRun(t.Context(), principal, "w", "run-1"); !errors.Is(err, agentsservice.ErrUnavailable) {
		t.Fatalf("bound GetRun() error = %v", err)
	}
}

func TestLarkAgentRunResultTruncatesLongOutput(t *testing.T) {
	t.Parallel()
	run := automation.Run{ID: "run-1", DefinitionID: "flow-1", Status: "succeeded", Nodes: []automation.NodeResult{{ID: "write", Status: automation.NodeSucceeded, Output: map[string]any{"text": strings.Repeat("长", larkAgentResultLimit+10)}}}}
	if text := larkAgentRunResult(run); !strings.Contains(text, "已截断") || !strings.Contains(text, "flow-1") {
		t.Fatalf("result = %q", text)
	}
	run.Nodes = nil
	if text := larkAgentRunResult(run); !strings.Contains(text, "没有节点输出") {
		t.Fatalf("empty result = %q", text)
	}
	for status, label := range map[string]string{"queued": "排队中", "canceling": "取消中", automation.StatusWaiting: "等待恢复", "succeeded": "已成功", "canceled": "已取消", "custom": "custom"} {
		if got := larkAgentRunStatus(status); got != label {
			t.Fatalf("status %s = %s", status, got)
		}
	}
	if summary := larkAgentRunSummary(automation.Run{ID: "run-1", Status: "succeeded", Trial: true}); !strings.Contains(summary, "试运行") || !strings.Contains(summary, "/result 查看结果") {
		t.Fatalf("summary = %q", summary)
	}
}

func TestLarkDisplayTimeUsesDeploymentZone(t *testing.T) {
	t.Parallel()
	value := time.Date(2026, 10, 8, 9, 30, 0, 0, time.UTC)
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	if got := larkDisplayTime(value, shanghai); got != "2026-10-08 17:30（UTC+08:00）" {
		t.Fatalf("Shanghai time = %q", got)
	}
	if got := larkDisplayTime(value, time.UTC); got != "2026-10-08 09:30（UTC+00:00）" {
		t.Fatalf("UTC time = %q", got)
	}
}

func TestLarkAgentRunConclusionSurvivesLargeArtifactMetadata(t *testing.T) {
	t.Parallel()
	const conclusion = "已复现并修复，草稿 PR：https://github.com/SkyMythos-ai/fusion-harness/pull/137"
	run := automation.Run{ID: "run", DefinitionID: "issue-to-pr", Status: "succeeded", Nodes: []automation.NodeResult{{ID: "execute", Status: automation.NodeSucceeded, Output: map[string]any{"files": strings.Repeat("artifact-metadata", larkAgentResultLimit), "result": conclusion}}}}
	text := larkAgentRunResult(run)
	if !strings.Contains(text, conclusion) || strings.Contains(text, "artifact-metadata") {
		t.Fatal("artifact metadata displaced the actual conclusion")
	}
	view := larkAgentRunView(run, "")
	if len(view.Outputs) != 1 || view.Outputs[0].Text != conclusion {
		t.Fatal("status card did not preserve the human conclusion")
	}
}
