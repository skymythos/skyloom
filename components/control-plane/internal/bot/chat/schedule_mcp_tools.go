package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	SkybotScheduleToolName           = "skybot_schedule"
	SkybotScheduleProviderName       = "skybot_schedule__v1"
	SkybotScheduleReportToolName     = "skybot_schedule_report"
	SkybotScheduleReportProviderName = "skybot_schedule_report__v1"
)

type skybotScheduleToolScope struct {
	UserID         string
	WorkspaceID    string
	ProjectID      string
	ConversationID string
	TurnID         string
	FromIMChannel  bool
	ReportSource   ScheduleRunReportSource
}

type skybotScheduleToolArgs struct {
	Mode               string                    `json:"mode"`
	ScheduleID         string                    `json:"scheduleId,omitempty"`
	Name               string                    `json:"name,omitempty"`
	Prompt             string                    `json:"prompt,omitempty"`
	ScheduleKind       SkybotScheduleKind        `json:"scheduleKind,omitempty"`
	CronExpr           string                    `json:"cronExpr,omitempty"`
	RunAt              *time.Time                `json:"runAt,omitempty"`
	UntilAt            *time.Time                `json:"untilAt,omitempty"`
	ScheduleSpec       json.RawMessage           `json:"scheduleSpec,omitempty"`
	Timezone           string                    `json:"timezone,omitempty"`
	SessionMode        SkybotScheduleSessionMode `json:"sessionMode,omitempty"`
	AutoArchive        *bool                     `json:"autoArchive,omitempty"`
	CaptureMemory      *bool                     `json:"captureMemory,omitempty"`
	MaxDurationSeconds *int                      `json:"maxDurationSeconds,omitempty"`
	CompletedReason    string                    `json:"completedReason,omitempty"`
}

type skybotScheduleEventEmitter func(context.Context, Event) error

func (w *Worker) localSkybotScheduleTools(scope skybotScheduleToolScope, scheduledTurn bool, ask agentruntime.RuntimeTool, authorize func(context.Context) error, emit skybotScheduleEventEmitter) ([]agentruntime.RuntimeTool, string, error) {
	if w == nil || w.config.Schedules == nil {
		return nil, "", nil
	}
	defs := []agentruntime.RuntimeToolDefinition{skybotScheduleToolDefinition()}
	if scheduledTurn && scope.ReportSource.Valid() {
		defs = append(defs, skybotScheduleReportToolDefinition())
	}
	tools, err := agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.TurnID != scope.TurnID || call.WorkspaceID != scope.WorkspaceID {
			return nil, ErrForbidden
		}
		if call.Name == SkybotScheduleReportProviderName || call.Name == SkybotScheduleReportToolName {
			if authorize != nil {
				if err := authorize(ctx); err != nil {
					return nil, err
				}
			}
			return w.execSkybotScheduleReportTool(ctx, scope, call, emit)
		}
		return w.execSkybotScheduleTool(ctx, scope, call, ask, authorize, emit)
	}))
	if err != nil {
		return nil, "", err
	}
	return tools, schedule.PromptHint(scope.FromIMChannel), nil
}

func emitSkybotScheduleMutationEvent(ctx context.Context, emit skybotScheduleEventEmitter, payload any) (json.RawMessage, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if emit != nil {
		_ = emit(ctx, Event{Type: EventSkybotScheduleUpdated, Data: encoded})
	}
	return encoded, nil
}

func skybotScheduleToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind:        agentruntime.RuntimeToolCommand,
		Scope:       agentruntime.RuntimeToolScopeIdentity,
		Name:        SkybotScheduleToolName,
		Version:     "v1",
		Description: "管理当前用户在个人云端沙箱中的 SkyBot 定时任务（列表、创建/修改、暂停、恢复、标记完成、删除、立即运行）。创建与修改在控制台会生成待保存草稿弹窗、在 IM 中会推送交互确认卡片，删除会先向用户二次确认。",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["mode"],
			"properties":{
				"mode":{"type":"string","enum":["list","create","update","pause","resume","complete","delete","run_now"]},
				"scheduleId":{"type":"string","maxLength":200},
				"name":{"type":"string","maxLength":120},
				"prompt":{"type":"string","maxLength":16384},
				"scheduleKind":{"type":"string","enum":["once","recurring"]},
				"cronExpr":{"type":"string","maxLength":120},
				"runAt":{"type":"string","format":"date-time"},
				"untilAt":{"type":"string","format":"date-time"},
				"scheduleSpec":{"type":"object"},
				"timezone":{"type":"string","maxLength":120},
				"sessionMode":{"type":"string","enum":["thread","fresh"]},
				"autoArchive":{"type":"boolean"},
				"captureMemory":{"type":"boolean"},
				"maxDurationSeconds":{"type":"integer","minimum":60},
				"completedReason":{"type":"string","maxLength":500}
			},
			"additionalProperties":false
		}`),
		OutputSchema:   json.RawMessage(`{"type":"object"}`),
		Interaction:    agentruntime.RuntimeInteractionUserQuestion,
		Timeout:        time.Hour,
		MaxOutputBytes: 128 << 10,
	}
}

func skybotScheduleReportToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind:        agentruntime.RuntimeToolCommand,
		Scope:       agentruntime.RuntimeToolScopeIdentity,
		Name:        SkybotScheduleReportToolName,
		Version:     "v1",
		Description: "在定时任务触发的运行结束前上报本次结果分类（finding 或 no_update）与收件箱摘要。",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"required":["outcome"],
			"properties":{
				"outcome":{"type":"string","enum":["finding","no_update"]},
				"title":{"type":"string","maxLength":160},
				"summary":{"type":"string","maxLength":1000}
			},
			"additionalProperties":false
		}`),
		OutputSchema:   json.RawMessage(`{"type":"object"}`),
		Timeout:        15 * time.Second,
		MaxOutputBytes: 32 << 10,
	}
}

func (w *Worker) execSkybotScheduleReportTool(ctx context.Context, scope skybotScheduleToolScope, call agentruntime.RuntimeToolCall, emit skybotScheduleEventEmitter) (json.RawMessage, error) {
	var report ScheduleRunReport
	if err := json.Unmarshal(call.Arguments, &report); err != nil {
		return nil, ErrInvalid
	}
	if report.Outcome != ScheduleOutcomeFinding && report.Outcome != ScheduleOutcomeNoUpdate {
		return nil, ErrInvalid
	}
	run, err := w.config.Schedules.RecordRunReport(ctx, scope.ReportSource, report, time.Now().UTC())
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	if emit != nil {
		if sched, getErr := w.config.Schedules.Get(ctx, scope.UserID, scope.WorkspaceID, run.ScheduleID); getErr == nil {
			_, _ = emitSkybotScheduleMutationEvent(ctx, emit, map[string]any{"action": "report", "schedule": sched, "run": run})
		}
	}
	return json.Marshal(map[string]any{"recorded": true, "run": run})
}

func (w *Worker) execSkybotScheduleTool(ctx context.Context, scope skybotScheduleToolScope, call agentruntime.RuntimeToolCall, ask agentruntime.RuntimeTool, authorize func(context.Context) error, emit skybotScheduleEventEmitter) (json.RawMessage, error) {
	var args skybotScheduleToolArgs
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return nil, ErrInvalid
	}
	now := time.Now().UTC()
	switch args.Mode {
	case "list":
		items, err := w.config.Schedules.List(ctx, scope.UserID, scope.WorkspaceID)
		if err != nil {
			return scheduleToolErrorJSON(err)
		}
		return json.Marshal(map[string]any{"items": items, "count": len(items)})
	case "create":
		if scope.FromIMChannel {
			return w.execSkybotScheduleCreateIM(ctx, scope, call, args, ask, authorize, emit, now)
		}
		return w.execSkybotScheduleCreateProposal(ctx, scope, args, now)
	case "update":
		if scope.FromIMChannel {
			return w.execSkybotScheduleUpdateIM(ctx, scope, call, args, ask, authorize, emit, now)
		}
		return w.execSkybotScheduleUpdateProposal(ctx, scope, args, now)
	case "pause", "resume":
		return w.execSkybotScheduleToggle(ctx, scope, args, emit, now)
	case "complete":
		return w.execSkybotScheduleComplete(ctx, scope, args, emit, now)
	case "delete":
		return w.execSkybotScheduleDelete(ctx, scope, call, args, ask, authorize, emit, now)
	case "run_now":
		return w.execSkybotScheduleRunNow(ctx, scope, args, emit, now)
	default:
		return nil, ErrInvalid
	}
}

func (w *Worker) execSkybotScheduleCreateProposal(ctx context.Context, scope skybotScheduleToolScope, args skybotScheduleToolArgs, now time.Time) (json.RawMessage, error) {
	if w.config.Proposals == nil {
		return nil, ErrCapabilityUnavailable
	}
	input := buildScheduleCreateInput(scope, args)
	normalized, _, err := ValidateScheduleInput(input, now)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	return w.proposeSkybotScheduleUpsert(ctx, scope, "create", "", normalized)
}

func (w *Worker) execSkybotScheduleUpdateProposal(ctx context.Context, scope skybotScheduleToolScope, args skybotScheduleToolArgs, now time.Time) (json.RawMessage, error) {
	if w.config.Proposals == nil {
		return nil, ErrCapabilityUnavailable
	}
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return nil, ErrInvalid
	}
	existing, err := w.config.Schedules.Get(ctx, scope.UserID, scope.WorkspaceID, id)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	input := mergeScheduleMutation(existing, args)
	normalized, _, err := ValidateScheduleInput(input, now)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	return w.proposeSkybotScheduleUpsert(ctx, scope, "update", existing.ID, normalized)
}

func (w *Worker) proposeSkybotScheduleUpsert(ctx context.Context, scope skybotScheduleToolScope, operation, scheduleID string, input SkybotScheduleInput) (json.RawMessage, error) {
	payload, summary, err := buildSkybotScheduleProposalPayload(scope.WorkspaceID, operation, scheduleID, input)
	if err != nil {
		return nil, err
	}
	proposal, err := w.config.Proposals.Propose(ctx, ProposeActionRequest{
		ConversationID: scope.ConversationID,
		TurnID:         scope.TurnID,
		WorkspaceID:    scope.WorkspaceID,
		UserID:         scope.UserID,
		Kind:           ActionSkybotScheduleUpsert,
		Summary:        summary,
		Payload:        payload,
	})
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	resp := map[string]any{
		"type":       "action_form",
		"actionType": string(ActionSkybotScheduleUpsert),
		"operation":  operation,
		"proposalId": proposal.ID,
		"status":     string(proposal.Status),
		"summary":    proposal.Summary,
		"nextStep":   "已向界面推送定时任务草稿，请提醒用户在确认弹窗或卡片中核对并点击保存后正式生效。",
	}
	if scheduleID != "" {
		resp["scheduleId"] = scheduleID
	}
	return json.Marshal(resp)
}

func (w *Worker) execSkybotScheduleToggle(ctx context.Context, scope skybotScheduleToolScope, args skybotScheduleToolArgs, emit skybotScheduleEventEmitter, now time.Time) (json.RawMessage, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return nil, ErrInvalid
	}
	existing, err := w.config.Schedules.Get(ctx, scope.UserID, scope.WorkspaceID, id)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	input := mergeScheduleMutation(existing, args)
	updated, err := w.config.Schedules.Update(ctx, scope.UserID, scope.WorkspaceID, id, input, now)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	return emitSkybotScheduleMutationEvent(ctx, emit, map[string]any{"action": args.Mode, "schedule": updated})
}

func (w *Worker) execSkybotScheduleCreateIM(ctx context.Context, scope skybotScheduleToolScope, call agentruntime.RuntimeToolCall, args skybotScheduleToolArgs, ask agentruntime.RuntimeTool, authorize func(context.Context) error, emit skybotScheduleEventEmitter, now time.Time) (json.RawMessage, error) {
	normalized, _, err := ValidateScheduleInput(buildScheduleCreateInput(scope, args), now)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	summary := schedule.FormatConfirmSummary("create", normalized.Name, string(normalized.ScheduleKind), normalized.CronExpr, normalized.RunAt, normalized.UntilAt, normalized.Timezone, string(normalized.SessionMode), normalized.Prompt)
	confirmed, err := confirmScheduleAction(ctx, ask, call, authorize, "create", summary)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		return emitSkybotScheduleMutationEvent(ctx, emit, skybotScheduleMutationEvent{Action: "create", Cancelled: true, Name: normalized.Name})
	}
	created, err := w.config.Schedules.Create(ctx, scope.UserID, scope.WorkspaceID, normalized, time.Now().UTC())
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	return emitSkybotScheduleMutationEvent(ctx, emit, skybotScheduleMutationEvent{Action: "create", Created: true, Schedule: &created})
}

func (w *Worker) execSkybotScheduleUpdateIM(ctx context.Context, scope skybotScheduleToolScope, call agentruntime.RuntimeToolCall, args skybotScheduleToolArgs, ask agentruntime.RuntimeTool, authorize func(context.Context) error, emit skybotScheduleEventEmitter, now time.Time) (json.RawMessage, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return nil, ErrInvalid
	}
	existing, err := w.config.Schedules.Get(ctx, scope.UserID, scope.WorkspaceID, id)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	normalized, _, err := ValidateScheduleInput(mergeScheduleMutation(existing, args), now)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	summary := schedule.FormatConfirmSummary("update", normalized.Name, string(normalized.ScheduleKind), normalized.CronExpr, normalized.RunAt, normalized.UntilAt, normalized.Timezone, string(normalized.SessionMode), normalized.Prompt)
	confirmed, err := confirmScheduleAction(ctx, ask, call, authorize, "update-"+id, summary)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		return emitSkybotScheduleMutationEvent(ctx, emit, skybotScheduleMutationEvent{Action: "update", Cancelled: true, Schedule: &existing})
	}
	updated, err := w.config.Schedules.Update(ctx, scope.UserID, scope.WorkspaceID, id, normalized, time.Now().UTC())
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	return emitSkybotScheduleMutationEvent(ctx, emit, skybotScheduleMutationEvent{Action: "update", Updated: true, Schedule: &updated})
}

func (w *Worker) execSkybotScheduleComplete(ctx context.Context, scope skybotScheduleToolScope, args skybotScheduleToolArgs, emit skybotScheduleEventEmitter, now time.Time) (json.RawMessage, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return nil, ErrInvalid
	}
	done, err := w.config.Schedules.Complete(ctx, scope.UserID, scope.WorkspaceID, id, args.CompletedReason, now)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	return emitSkybotScheduleMutationEvent(ctx, emit, map[string]any{"action": "complete", "schedule": done})
}

func (w *Worker) execSkybotScheduleDelete(ctx context.Context, scope skybotScheduleToolScope, call agentruntime.RuntimeToolCall, args skybotScheduleToolArgs, ask agentruntime.RuntimeTool, authorize func(context.Context) error, emit skybotScheduleEventEmitter, now time.Time) (json.RawMessage, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return nil, ErrInvalid
	}
	existing, err := w.config.Schedules.Get(ctx, scope.UserID, scope.WorkspaceID, id)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	summary := fmt.Sprintf("永久删除定时任务「%s」（%s），删除后将停止所有后续自动调度。", existing.Name, existing.Timezone)
	confirmed, err := confirmScheduleAction(ctx, ask, call, authorize, "delete-"+id, summary)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		return emitSkybotScheduleMutationEvent(ctx, emit, map[string]any{"action": "delete", "cancelled": true, "schedule": existing})
	}
	if err = w.config.Schedules.Delete(ctx, scope.UserID, scope.WorkspaceID, id, now); err != nil {
		return scheduleToolErrorJSON(err)
	}
	return emitSkybotScheduleMutationEvent(ctx, emit, map[string]any{"action": "delete", "deleted": true, "schedule": existing})
}

func (w *Worker) execSkybotScheduleRunNow(ctx context.Context, scope skybotScheduleToolScope, args skybotScheduleToolArgs, emit skybotScheduleEventEmitter, now time.Time) (json.RawMessage, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return nil, ErrInvalid
	}
	claimed, err := w.config.Schedules.ClaimManual(ctx, scope.UserID, scope.WorkspaceID, id, now)
	if err != nil {
		return scheduleToolErrorJSON(err)
	}
	if w.config.SchedulePoller != nil {
		go w.config.SchedulePoller.DispatchClaimed(context.WithoutCancel(ctx), claimed)
	}
	return emitSkybotScheduleMutationEvent(ctx, emit, map[string]any{"action": "run_now", "schedule": claimed.Schedule, "run": claimed.Run})
}

func confirmScheduleAction(ctx context.Context, ask agentruntime.RuntimeTool, call agentruntime.RuntimeToolCall, authorize func(context.Context) error, tag, summary string) (bool, error) {
	if ask.Definition().Name == "" {
		return false, ErrCapabilityUnavailable
	}
	key := fmt.Sprintf("skybot-schedule-%x", sha256.Sum256([]byte(call.TurnID+"\x00"+tag+"\x00"+call.SourceCallID)))
	ok, err := ConfirmRuntimeOperation(ctx, ask, call, key, summary)
	if err != nil || !ok {
		return false, err
	}
	if authorize != nil {
		if err = authorize(ctx); err != nil {
			return false, err
		}
	}
	return true, nil
}

func scheduleToolErrorJSON(err error) (json.RawMessage, error) {
	code := "skybot.schedule.failed"
	switch {
	case errors.Is(err, ErrScheduleNotFound):
		code = "skybot.schedule.not_found"
	case errors.Is(err, ErrScheduleIntervalTooShort):
		code = "skybot.schedule.interval_too_short"
	case errors.Is(err, ErrScheduleConflict):
		code = "skybot.schedule.in_flight"
	case errors.Is(err, ErrScheduleCloudSandboxOnly):
		code = "skybot.schedule.cloud_sandbox_only"
	case errors.Is(err, ErrInvalid):
		code = "skybot.schedule.invalid"
	}
	return json.Marshal(map[string]any{"error": code, "message": err.Error()})
}

func scheduleRootReportSource(accepted api.Accept, scope skybotScheduleToolScope) ScheduleRunReportSource {
	message := accepted.Message
	if !matchesScheduledRootMessage(accepted, scope) {
		return ScheduleRunReportSource{}
	}
	text := strings.TrimSpace(message.Text)
	tag := "<schedule_run_id>"
	at := strings.LastIndex(text, tag)
	if at < 0 || !strings.HasSuffix(text, "</schedule_run_id>") {
		return ScheduleRunReportSource{}
	}
	runID := strings.TrimSuffix(text[at+len(tag):], "</schedule_run_id>")
	return ScheduleRunReportSource{
		RunID: runID, UserID: scope.UserID, WorkspaceID: scope.WorkspaceID, ConversationID: scope.ConversationID,
		TurnID: scope.TurnID, MessageID: message.ID,
	}
}

func matchesScheduledRootMessage(accepted api.Accept, scope skybotScheduleToolScope) bool {
	c, message, turn := accepted.Conversation, accepted.Message, accepted.Turn
	return c.ID == scope.ConversationID && c.UserID == scope.UserID && c.WorkspaceID == scope.WorkspaceID &&
		turn.ID == scope.TurnID && message.Role == "user" && message.MainInput == nil && message.ID == turn.MessageID &&
		message.ConversationID == scope.ConversationID && message.TurnID == scope.TurnID
}
