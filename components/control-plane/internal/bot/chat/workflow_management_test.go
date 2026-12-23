package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestWorkflowManagementToolsAreAvailable(t *testing.T) {
	tools, _, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cancel_workflow__v1", "delete_workflow__v1"} {
		workflowToolByName(t, resolved, name)
	}
}

type workflowManagementRecorder struct {
	principal    iam.Principal
	resolveErr   error
	operationErr error
	canceled     [][4]string
	deleted      [][2]string
}

func (r *workflowManagementRecorder) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return r.principal, r.resolveErr
}
func (r *workflowManagementRecorder) CancelTask(_ context.Context, workspaceID, taskID, userID, reason string) error {
	r.canceled = append(r.canceled, [4]string{workspaceID, taskID, userID, reason})
	return r.operationErr
}
func (r *workflowManagementRecorder) Delete(_ context.Context, workspaceID, taskID string) error {
	r.deleted = append(r.deleted, [2]string{workspaceID, taskID})
	return r.operationErr
}

func managementFixture(t *testing.T) (*workspaceagent.WorkflowProposalTools, *workflowManagementRecorder, workspaceagent.Turn, iam.Principal) {
	t.Helper()
	tools, _, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	recorder := &workflowManagementRecorder{principal: principal}
	tools.ConfigPtrForTest().TaskControl = recorder
	tools.ConfigPtrForTest().TaskDeleter = recorder
	tools.ConfigPtrForTest().Principals = recorder
	return tools, recorder, turn, principal
}

func TestWorkflowManagementUsesBoundIdentityAndTruthfulReceipts(t *testing.T) {
	tools, recorder, turn, principal := managementFixture(t)
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	output := callWorkflowTool(t, resolved, workspaceagent.CancelWorkflowToolName, turn, map[string]any{"workspaceId": turn.WorkspaceID, "taskId": " task-garbage ", "reason": "用户要求取消"})
	if output["status"] != "accepted" || len(recorder.canceled) != 1 || recorder.canceled[0] != [4]string{turn.WorkspaceID, "task-garbage", turn.UserID, "用户要求取消"} {
		t.Fatalf("output=%v calls=%v", output, recorder.canceled)
	}
	if !workflowToolByName(t, resolved, workspaceagent.CancelWorkflowToolName).ValidateOutput(output) {
		t.Fatal("invalid cancel receipt")
	}
	output = callWorkflowTool(t, resolved, workspaceagent.DeleteWorkflowToolName, turn, map[string]any{"workspaceId": turn.WorkspaceID, "taskId": "task-garbage"})
	if output["status"] != "deleted" || len(recorder.deleted) != 1 || recorder.deleted[0] != [2]string{turn.WorkspaceID, "task-garbage"} {
		t.Fatalf("output=%v calls=%v", output, recorder.deleted)
	}
	if !workflowToolByName(t, resolved, workspaceagent.DeleteWorkflowToolName).ValidateOutput(output) {
		t.Fatal("invalid delete receipt")
	}
}

func TestWorkflowManagementRespectsPlanAndCurrentApprovalPolicy(t *testing.T) {
	for _, test := range []struct {
		name     string
		mode     workspaceagent.ActionMode
		workMode workspaceagent.WorkMode
		status   string
	}{
		{"plan", workspaceagent.ActionModeAutomatic, workspaceagent.WorkModePlan, "plan_only"},
		{"smart", workspaceagent.ActionModeSmartApproval, workspaceagent.WorkModeDefault, "requires_approval"},
		{"confirm each", workspaceagent.ActionModeConfirmEach, workspaceagent.WorkModeDefault, "requires_approval"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tools, recorder, turn, principal := managementFixture(t)
			turn.WorkMode = test.workMode
			modes := &workflowActionModes{mode: workspaceagent.ActionModeAutomatic}
			tools.ConfigPtrForTest().ActionModes, _ = workspaceagent.NewActionModeService(modes)
			resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
			if err != nil {
				t.Fatal(err)
			}
			// 注册工具之后策略降低也要生效，不能缓存旧 automatic 授权。
			modes.mode = test.mode
			for _, name := range []string{workspaceagent.CancelWorkflowToolName, workspaceagent.DeleteWorkflowToolName} {
				output := callWorkflowTool(t, resolved, name, turn, map[string]any{"workspaceId": turn.WorkspaceID, "taskId": "task-garbage"})
				link := "/w/workspace-a/tasks/task-garbage"
				if name == workspaceagent.DeleteWorkflowToolName {
					link = "/w/workspace-a/tasks"
				}
				if output["status"] != test.status || output["link"] != link {
					t.Fatalf("output=%v", output)
				}
			}
			if len(recorder.canceled)+len(recorder.deleted) != 0 {
				t.Fatal("denied operation executed")
			}
		})
	}
}

func TestWorkflowManagementRejectsCrossScopeAndRevokedAccess(t *testing.T) {
	for _, name := range []string{workspaceagent.CancelWorkflowToolName, workspaceagent.DeleteWorkflowToolName} {
		for _, test := range []string{"workspace", "turn", "user", "revoked", "resolver failure", "self approval", "empty task"} {
			t.Run(name+"/"+test, func(t *testing.T) {
				tools, recorder, turn, principal := managementFixture(t)
				resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
				if err != nil {
					t.Fatal(err)
				}
				arguments := map[string]any{"workspaceId": turn.WorkspaceID, "taskId": "task-garbage"}
				call := agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: name}
				switch test {
				case "workspace":
					arguments["workspaceId"] = "other"
				case "turn":
					call.TurnID = "other"
				case "user":
					recorder.principal.SubjectID = "other"
				case "revoked":
					recorder.principal.WorkspaceIDs = nil
				case "resolver failure":
					recorder.resolveErr = errors.New("identity unavailable")
				case "self approval":
					arguments["confirmed"] = true
				case "empty task":
					arguments["taskId"] = " "
				}
				call.Arguments, _ = json.Marshal(arguments)
				if _, err = workflowToolByName(t, resolved, name).Execute(t.Context(), call); err == nil {
					t.Fatal("expected rejection")
				}
				if len(recorder.canceled)+len(recorder.deleted) != 0 {
					t.Fatal("unauthorized operation executed")
				}
			})
		}
	}
}

func TestWorkflowManagementDoesNotReportSuccessOnServiceFailure(t *testing.T) {
	for _, name := range []string{workspaceagent.CancelWorkflowToolName, workspaceagent.DeleteWorkflowToolName} {
		t.Run(name, func(t *testing.T) {
			tools, recorder, turn, principal := managementFixture(t)
			recorder.operationErr = errors.New("resource cleanup failed")
			resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]any{"workspaceId": turn.WorkspaceID, "taskId": "task-garbage"})
			out, err := workflowToolByName(t, resolved, name).Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: name, Arguments: raw})
			if err == nil || len(out) != 0 {
				t.Fatalf("failure masked: %s %v", out, err)
			}
		})
	}
}

func TestWorkflowManagementIsHiddenWithoutTrustedServices(t *testing.T) {
	tools, _, turn, principal := managementFixture(t)
	tools.ConfigPtrForTest().Principals = nil
	resolved, _, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range resolved {
		if tool.Definition().ProviderName() == workspaceagent.CancelWorkflowToolName || tool.Definition().ProviderName() == workspaceagent.DeleteWorkflowToolName {
			t.Fatal("unavailable management exposed")
		}
	}
}
