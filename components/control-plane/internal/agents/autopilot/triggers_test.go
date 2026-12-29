package autopilot_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type triggerTestOrch struct {
	runs    map[string]managed.RunRecord
	appends []string
}

func newTriggerTestOrch() *triggerTestOrch {
	return &triggerTestOrch{runs: make(map[string]managed.RunRecord)}
}

func (o *triggerTestOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	rec := managed.RunRecord{
		WorkspaceID: spec.WorkspaceID,
		RunID:       spec.RunID,
		Domain:      managed.DomainSession,
		State:       managed.StateWaiting,
		WaitKind:    managed.WaitKindIdleWarm,
		Spec:        spec,
		Result: managed.RunResult{
			TurnCount: 1,
			Nodes:     map[string]managed.NodeResult{"agent": {State: string(managed.StateCompleted), OutputText: "账单核对完成"}},
		},
	}
	o.runs[spec.RunID] = rec
	return rec, nil
}

func (o *triggerTestOrch) GetRun(_ context.Context, _, runID string) (managed.RunRecord, error) {
	rec, ok := o.runs[runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	return rec, nil
}

func (o *triggerTestOrch) AppendSessionTurn(_ context.Context, _, runID, input string) (managed.RunRecord, error) {
	rec, ok := o.runs[runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	o.appends = append(o.appends, input)
	rec.Result.TurnCount++
	o.runs[runID] = rec
	return rec, nil
}

func (o *triggerTestOrch) ResolveToolApproval(context.Context, string, string, string, uint64, managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	return managed.RunRecord{}, false, nil
}

func (o *triggerTestOrch) CancelRun(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, nil
}

func (o *triggerTestOrch) Live() *managed.LiveHub { return managed.NewLiveHub(8) }

func TestPureEmployeeManagedAgentAutoEnvironmentLiveSyncAndUnifiedTriggerSessions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	owner := iam.Principal{
		SubjectID:    "user-owner",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws-fin"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-fin", Role: iam.WorkspaceAdmin}},
	}
	emp := employee.Instance{
		EmployeeID:  "emp-billing",
		OwnerUserID: owner.SubjectID,
		DisplayName: "财务查账专员",
		Kind:        employee.Professional,
		Lifecycle:   employee.Active,
		Revision:    1,
		Configuration: &employee.Configuration{
			Responsibility: "负责销售客户账单核对",
			Instructions:   "第一版查账指令",
			DefaultModel:   &employee.ModelRef{GatewayID: "gw", Model: "deepseek-v3"},
		},
	}
	orch := newTriggerTestOrch()
	fixedNow := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	svc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(),
		Orch:  orch,
		Now:   func() time.Time { return fixedNow },
		EnsureDefaultEnvironment: func(_ context.Context, _ iam.Principal, ws string) (string, error) {
			return "env-default-" + ws, nil
		},
		ResolveEnvironmentImage: func(_ context.Context, _, envID string) (string, string, error) {
			return "tpl-agents", "sha256:" + strings.Repeat("e", 64), nil
		},
		ResolveSessionModel: func(_ context.Context, _, ref string) (string, managed.ModelSpec, error) {
			return "deepseek", managed.ModelSpec{Protocol: "openai-chat-completions", ModelID: ref, BaseURL: "http://proxy/v1"}, nil
		},
		LoadEmployeeSource: func(_ context.Context, _ iam.Principal, _, id string) (employee.Instance, error) {
			if id != emp.EmployeeID {
				return employee.Instance{}, employee.ErrNotFound
			}
			return emp, nil
		},
	}

	saved, err := svc.SaveAgent(ctx, owner, autopilot.ManagedAgent{
		WorkspaceID:   "ws-fin",
		Name:          "财务查账服务",
		SourceMode:    autopilot.SourceModeEmployee,
		EmployeeRefID: "emp-billing",
		Triggers: []autopilot.AgentTrigger{
			{ID: "trg-cron", Kind: autopilot.TriggerKindSchedule, Name: "每日逾期对账晨报", Enabled: true, CronExpr: "0 9 * * *", Timezone: "Asia/Shanghai", Prompt: "核对万哥昨日待结清账单"},
			{ID: "trg-hook", Kind: autopilot.TriggerKindWebhook, Name: "ERP 回款自动核销", Enabled: true, EventTopic: "erp.payment.received", Prompt: "收到回款单后自动核对尾差"},
		},
	}, 0)
	if err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	if saved.EnvironmentID != "env-default-ws-fin" || saved.PublishedVersion == nil || saved.HasDraftChanges || saved.Instructions != "第一版查账指令" {
		t.Fatalf("expected auto-environment + live employee hydration + auto-publish, got %+v", saved)
	}

	emp.Revision = 2
	emp.Configuration.Instructions = "更新后的第二版查账指令（无需手动重发版）"

	dueSessions, err := svc.EvaluateDueWorkspaceTriggers(iam.WithPrincipal(ctx, owner), "ws-fin", fixedNow)
	if err != nil || len(dueSessions) != 1 {
		t.Fatalf("expected 1 due schedule session at 09:00 Asia/Shanghai (01:00 UTC), got %d err=%v", len(dueSessions), err)
	}
	cronSess := dueSessions[0]
	if cronSess.Channel != "schedule" || !strings.Contains(cronSess.Summary, "核对万哥昨日待结清账单") {
		t.Fatalf("unexpected schedule session: %+v", cronSess)
	}
	submittedRun := orch.runs[cronSess.ManagedRunID]
	if submittedRun.Spec.Nodes[0].Model.Instructions != "更新后的第二版查账指令（无需手动重发版）" {
		t.Fatalf("expected saved employee changes to take effect immediately on session launch, got %q", submittedRun.Spec.Nodes[0].Model.Instructions)
	}

	resumed, err := svc.PostSessionEvent(iam.WithPrincipal(ctx, owner), "ws-fin", cronSess.ID, owner.SubjectID, autopilot.PostEventInput{
		Type: "user.message",
		Text: "顺便展开万哥第三页发票明细",
	})
	if err != nil || resumed.TurnCount != 2 || len(orch.appends) != 1 {
		t.Fatalf("expected schedule session resumable via sessionId, got %+v err=%v", resumed, err)
	}

	hookSess, err := svc.CreateSession(iam.WithPrincipal(ctx, owner), "ws-fin", saved.ID, owner.SubjectID, autopilot.CreateSessionInput{
		TriggerID:    "trg-hook",
		EventPayload: json.RawMessage(`{"paymentId":"PAY-20261229","amount":20000}`),
	})
	if err != nil || hookSess.Channel != "event:erp.payment.received" {
		t.Fatalf("expected webhook trigger session with event channel, got %+v err=%v", hookSess, err)
	}
	hookRun := orch.runs[hookSess.ManagedRunID]
	if !strings.Contains(hookRun.Spec.Nodes[0].Prompt, "PAY-20261229") {
		t.Fatalf("expected webhook event payload injected into session prompt, got %q", hookRun.Spec.Nodes[0].Prompt)
	}
}
