package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const (
	// ActionSkybotScheduleUpsert 表示由对话工具起草、等待用户在弹窗/卡片确认保存的定时任务提案。
	ActionSkybotScheduleUpsert ActionKind = "skybot_schedule.upsert"
)

const skybotScheduleResourceKind = "skybot_schedule"

// SkybotScheduleProposalPayload 保存定时任务创建或修改提案的结构化预填载荷。
type SkybotScheduleProposalPayload struct {
	WorkspaceID        string                    `json:"workspaceId"`
	Operation          string                    `json:"operation"`
	ScheduleID         string                    `json:"scheduleId,omitempty"`
	ProjectID          string                    `json:"projectId,omitempty"`
	ConversationID     string                    `json:"conversationId,omitempty"`
	Name               string                    `json:"name"`
	Prompt             string                    `json:"prompt"`
	ScheduleKind       SkybotScheduleKind        `json:"scheduleKind"`
	CronExpr           string                    `json:"cronExpr,omitempty"`
	RunAt              *time.Time                `json:"runAt,omitempty"`
	UntilAt            *time.Time                `json:"untilAt,omitempty"`
	ScheduleSpec       json.RawMessage           `json:"scheduleSpec,omitempty"`
	Timezone           string                    `json:"timezone"`
	SessionMode        SkybotScheduleSessionMode `json:"sessionMode"`
	AutoArchive        bool                      `json:"autoArchive,omitempty"`
	CaptureMemory      bool                      `json:"captureMemory,omitempty"`
	MaxDurationSeconds *int                      `json:"maxDurationSeconds,omitempty"`
	Enabled            *bool                     `json:"enabled,omitempty"`
	ActionMode         ActionMode                `json:"actionMode,omitempty"`
	RuntimeID          string                    `json:"runtimeId,omitempty"`
	ModelGatewayID     string                    `json:"modelGatewayId,omitempty"`
	ModelID            string                    `json:"modelId,omitempty"`
	GraceSeconds       int                       `json:"graceSeconds,omitempty"`
	RetentionKeepRuns  int                       `json:"retentionKeepRuns,omitempty"`
}

func validSkybotScheduleProposalPayload(payload json.RawMessage, workspaceID string) bool {
	if !agentruntime.ValidToolSchema(payload) {
		return false
	}
	var req SkybotScheduleProposalPayload
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return false
	}
	if req.WorkspaceID != workspaceID || !validScheduleProposalOperation(req) {
		return false
	}
	return validScheduleProposalFields(req)
}

func validScheduleProposalOperation(req SkybotScheduleProposalPayload) bool {
	hasID := strings.TrimSpace(req.ScheduleID) != ""
	switch req.Operation {
	case "create":
		return !hasID
	case "update":
		return hasID
	default:
		return false
	}
}

func validScheduleProposalFields(req SkybotScheduleProposalPayload) bool {
	name := strings.TrimSpace(req.Name)
	prompt := strings.TrimSpace(req.Prompt)
	if name == "" || len(name) > 120 || prompt == "" || len(prompt) > 16384 {
		return false
	}
	if strings.TrimSpace(req.Timezone) == "" {
		return false
	}
	validKind := req.ScheduleKind == ScheduleKindOnce || req.ScheduleKind == ScheduleKindRecurring
	validSession := req.SessionMode == ScheduleSessionFresh || req.SessionMode == ScheduleSessionThread
	return validKind && validSession
}

func buildSkybotScheduleProposalPayload(workspaceID, operation, scheduleID string, input SkybotScheduleInput) (json.RawMessage, string, error) {
	enabled := input.Enabled
	payload := SkybotScheduleProposalPayload{
		WorkspaceID:        workspaceID,
		Operation:          operation,
		ScheduleID:         strings.TrimSpace(scheduleID),
		ProjectID:          strings.TrimSpace(input.ProjectID),
		ConversationID:     strings.TrimSpace(input.ConversationID),
		Name:               strings.TrimSpace(input.Name),
		Prompt:             strings.TrimSpace(input.Prompt),
		ScheduleKind:       input.ScheduleKind,
		CronExpr:           strings.TrimSpace(input.CronExpr),
		RunAt:              input.RunAt,
		UntilAt:            input.UntilAt,
		ScheduleSpec:       cloneJSON(input.ScheduleSpec),
		Timezone:           strings.TrimSpace(input.Timezone),
		SessionMode:        input.SessionMode,
		AutoArchive:        input.AutoArchive,
		CaptureMemory:      input.CaptureMemory,
		MaxDurationSeconds: input.MaxDurationSeconds,
		Enabled:            &enabled,
		ActionMode:         input.ActionMode,
		RuntimeID:          strings.TrimSpace(input.RuntimeID),
		ModelGatewayID:     strings.TrimSpace(input.ModelGatewayID),
		ModelID:            strings.TrimSpace(input.ModelID),
		GraceSeconds:       input.GraceSeconds,
		RetentionKeepRuns:  input.RetentionKeepRuns,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	summary := fmt.Sprintf("创建定时任务「%s」", payload.Name)
	if operation == "update" {
		summary = fmt.Sprintf("更新定时任务「%s」", payload.Name)
	}
	return encoded, summary, nil
}

// SkybotScheduleReceiptVerifier 校验用户提交的定时任务表单回执对应本用户工作区内的真实定时任务。
type SkybotScheduleReceiptVerifier struct {
	Schedules SkybotScheduleStore
}

// VerifyActionReceipt 在定时任务表复核目标任务归属当前用户与工作区，并生成可信跳转链接。
func (v *SkybotScheduleReceiptVerifier) VerifyActionReceipt(ctx context.Context, principal identity.Principal, proposal ActionProposal, result ActionResult) (ActionResult, error) {
	if !v.validReceiptInput(principal, proposal, result) {
		return ActionResult{}, ErrInvalid
	}
	var payload SkybotScheduleProposalPayload
	if json.Unmarshal(proposal.Payload, &payload) != nil {
		return ActionResult{}, ErrInvalid
	}
	if payload.Operation == "update" && payload.ScheduleID != result.ResourceID {
		return ActionResult{}, ErrInvalid
	}
	sched, err := v.Schedules.Get(ctx, principal.SubjectID, proposal.WorkspaceID, result.ResourceID)
	if err != nil {
		return ActionResult{}, err
	}
	return ActionResult{
		ResourceKind: skybotScheduleResourceKind,
		ResourceID:   sched.ID,
		Link:         fmt.Sprintf("/w/%s/skybot/schedules?schedule=%s", proposal.WorkspaceID, sched.ID),
	}, nil
}

func (v *SkybotScheduleReceiptVerifier) validReceiptInput(principal identity.Principal, proposal ActionProposal, result ActionResult) bool {
	if v == nil || v.Schedules == nil {
		return false
	}
	return proposal.Kind == ActionSkybotScheduleUpsert &&
		proposal.UserID == principal.SubjectID &&
		result.ResourceKind == skybotScheduleResourceKind &&
		strings.TrimSpace(result.ResourceID) != ""
}

type skybotScheduleMutationEvent struct {
	Action    string          `json:"action"`
	Created   bool            `json:"created,omitempty"`
	Updated   bool            `json:"updated,omitempty"`
	Cancelled bool            `json:"cancelled,omitempty"`
	Name      string          `json:"name,omitempty"`
	Schedule  *SkybotSchedule `json:"schedule,omitempty"`
}

func buildScheduleCreateInput(scope skybotScheduleToolScope, args skybotScheduleToolArgs) SkybotScheduleInput {
	sessionMode := args.SessionMode
	if sessionMode == "" {
		sessionMode = ScheduleSessionThread
	}
	convID := ""
	if sessionMode == ScheduleSessionThread {
		convID = scope.ConversationID
	}
	return SkybotScheduleInput{
		ProjectID:           scope.ProjectID,
		ConversationID:      convID,
		Name:                args.Name,
		ScheduleKind:        args.ScheduleKind,
		CronExpr:            args.CronExpr,
		RunAt:               args.RunAt,
		UntilAt:             args.UntilAt,
		ScheduleSpec:        args.ScheduleSpec,
		Timezone:            args.Timezone,
		Prompt:              args.Prompt,
		SessionMode:         sessionMode,
		AutoArchive:         args.AutoArchive != nil && *args.AutoArchive,
		ActionMode:          ActionModeAutomatic,
		MaxDurationSeconds:  args.MaxDurationSeconds,
		ModelAuthoredPrompt: true,
		Enabled:             true,
		CaptureMemory:       args.CaptureMemory != nil && *args.CaptureMemory,
	}
}

func mergeScheduleMutation(existing SkybotSchedule, args skybotScheduleToolArgs) SkybotScheduleInput {
	input := SkybotScheduleInput{
		ProjectID:           existing.ProjectID,
		ConversationID:      existing.ConversationID,
		Name:                existing.Name,
		ScheduleKind:        existing.ScheduleKind,
		CronExpr:            existing.CronExpr,
		RunAt:               existing.RunAt,
		UntilAt:             existing.UntilAt,
		ScheduleSpec:        existing.ScheduleSpec,
		Timezone:            existing.Timezone,
		Prompt:              existing.Prompt,
		SessionMode:         existing.SessionMode,
		AutoArchive:         existing.AutoArchive,
		ActionMode:          existing.ActionMode,
		MaxDurationSeconds:  existing.MaxDurationSeconds,
		ModelAuthoredPrompt: existing.ModelAuthoredPrompt,
		RuntimeID:           existing.RuntimeID,
		ModelGatewayID:      existing.ModelGatewayID,
		ModelID:             existing.ModelID,
		Enabled:             existing.Enabled,
		GraceSeconds:        existing.GraceSeconds,
		RetentionKeepRuns:   existing.RetentionKeepRuns,
		CaptureMemory:       existing.CaptureMemory,
	}
	applyScheduleArgOverrides(&input, args)
	switch args.Mode {
	case "pause":
		input.Enabled = false
	case "resume":
		input.Enabled = true
	}
	return input
}

func applyScheduleArgOverrides(input *SkybotScheduleInput, args skybotScheduleToolArgs) {
	applyScheduleCoreOverrides(input, args)
	applySchedulePolicyOverrides(input, args)
}

func applyScheduleCoreOverrides(input *SkybotScheduleInput, args skybotScheduleToolArgs) {
	if strings.TrimSpace(args.Name) != "" {
		input.Name = args.Name
	}
	if strings.TrimSpace(args.Prompt) != "" {
		input.Prompt = args.Prompt
	}
	if args.ScheduleKind != "" {
		input.ScheduleKind = args.ScheduleKind
	}
	if strings.TrimSpace(args.CronExpr) != "" {
		input.CronExpr = args.CronExpr
	}
	if args.RunAt != nil {
		input.RunAt = args.RunAt
	}
	if args.UntilAt != nil {
		input.UntilAt = args.UntilAt
	}
}

func applySchedulePolicyOverrides(input *SkybotScheduleInput, args skybotScheduleToolArgs) {
	if len(args.ScheduleSpec) > 0 {
		input.ScheduleSpec = args.ScheduleSpec
	}
	if strings.TrimSpace(args.Timezone) != "" {
		input.Timezone = args.Timezone
	}
	if args.SessionMode != "" {
		input.SessionMode = args.SessionMode
	}
	if args.AutoArchive != nil {
		input.AutoArchive = *args.AutoArchive
	}
	if args.CaptureMemory != nil {
		input.CaptureMemory = *args.CaptureMemory
	}
	if args.MaxDurationSeconds != nil {
		input.MaxDurationSeconds = args.MaxDurationSeconds
	}
}
