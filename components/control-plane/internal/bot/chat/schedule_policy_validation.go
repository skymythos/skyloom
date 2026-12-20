package workspaceagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// TruncateInboxSummary 提取助手回复首段并截断为适合收件箱展示的简明摘要。
func TruncateInboxSummary(raw string) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	runes := []rune(clean)
	if len(runes) <= maxScheduleSummaryRunes {
		return clean
	}
	return string(runes[:maxScheduleSummaryRunes-1]) + "…"
}

func normalizeScheduleInput(input SkybotScheduleInput) (SkybotScheduleInput, error) {
	if strings.TrimSpace(input.MachineID) != "" {
		return SkybotScheduleInput{}, ErrScheduleCloudSandboxOnly
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Prompt = strings.TrimSpace(input.Prompt)
	input.CronExpr = strings.TrimSpace(input.CronExpr)
	input.Timezone = strings.TrimSpace(input.Timezone)
	if input.Timezone == "" {
		input.Timezone = "UTC"
	}
	if input.Name == "" || len(input.Name) > maxScheduleNameBytes || input.Prompt == "" || len(input.Prompt) > maxSchedulePromptBytes {
		return SkybotScheduleInput{}, ErrInvalid
	}
	if err := normalizeScheduleDefaults(&input); err != nil {
		return SkybotScheduleInput{}, err
	}
	return input, nil
}

func normalizeScheduleDefaults(input *SkybotScheduleInput) error {
	if err := normalizeScheduleModeAndKind(input); err != nil {
		return err
	}
	return normalizeScheduleLimits(input)
}

func normalizeScheduleModeAndKind(input *SkybotScheduleInput) error {
	if input.ScheduleKind == "" {
		if input.RunAt != nil && input.CronExpr == "" {
			input.ScheduleKind = ScheduleKindOnce
		} else {
			input.ScheduleKind = ScheduleKindRecurring
		}
	}
	if input.ScheduleKind != ScheduleKindOnce && input.ScheduleKind != ScheduleKindRecurring {
		return ErrInvalid
	}
	if input.SessionMode == "" {
		if strings.TrimSpace(input.ConversationID) != "" {
			input.SessionMode = ScheduleSessionThread
		} else {
			input.SessionMode = ScheduleSessionFresh
		}
	}
	if input.SessionMode != ScheduleSessionFresh && input.SessionMode != ScheduleSessionThread {
		return ErrInvalid
	}
	return nil
}

func normalizeScheduleLimits(input *SkybotScheduleInput) error {
	if input.ActionMode == "" {
		input.ActionMode = ActionModeAutomatic
	}
	if !ValidActionMode(input.ActionMode) {
		return ErrInvalid
	}
	if input.MaxDurationSeconds != nil && *input.MaxDurationSeconds < MinGraceWindowSec {
		return ErrInvalid
	}
	if len(input.ScheduleSpec) > maxScheduleSpecBytes || (len(input.ScheduleSpec) > 0 && !json.Valid(input.ScheduleSpec)) {
		return ErrInvalid
	}
	input.GraceSeconds = EffectiveGraceSec(input.GraceSeconds)
	if input.RetentionKeepRuns < 1 {
		input.RetentionKeepRuns = DefaultRetentionKeepRuns
	}
	return nil
}

// ValidateScheduleInput 校验并规范化定时任务输入，返回校验后的输入与首次触发时间。
func ValidateScheduleInput(input SkybotScheduleInput, now time.Time) (SkybotScheduleInput, time.Time, error) {
	normalized, err := normalizeScheduleInput(input)
	if err != nil {
		return SkybotScheduleInput{}, time.Time{}, err
	}
	loc, err := time.LoadLocation(normalized.Timezone)
	if err != nil {
		return SkybotScheduleInput{}, time.Time{}, fmt.Errorf("%w: invalid timezone", ErrInvalid)
	}
	if normalized.ScheduleKind == ScheduleKindOnce {
		return validateOnceScheduleInput(normalized, now)
	}
	return validateRecurringScheduleInput(normalized, loc, now)
}

func validateOnceScheduleInput(normalized SkybotScheduleInput, now time.Time) (SkybotScheduleInput, time.Time, error) {
	if normalized.RunAt == nil || !normalized.RunAt.UTC().After(now.UTC()) {
		return SkybotScheduleInput{}, time.Time{}, fmt.Errorf("%w: runAt must be in the future", ErrInvalid)
	}
	normalized.CronExpr = ""
	runAtUTC := normalized.RunAt.UTC()
	normalized.RunAt = &runAtUTC
	return normalized, runAtUTC, nil
}

func validateRecurringScheduleInput(normalized SkybotScheduleInput, loc *time.Location, now time.Time) (SkybotScheduleInput, time.Time, error) {
	spec, err := automation.ParseCron(normalized.CronExpr)
	if err != nil {
		return SkybotScheduleInput{}, time.Time{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	isSub := native.IsSandboxSubscriptionGateway(normalized.ModelGatewayID)
	if err = validateCronMinInterval(spec, loc, now, isSub); err != nil {
		return SkybotScheduleInput{}, time.Time{}, err
	}
	next, ok := spec.Next(now.UTC(), loc)
	if !ok {
		return SkybotScheduleInput{}, time.Time{}, fmt.Errorf("%w: cron never fires", ErrInvalid)
	}
	nextUTC := next.UTC()
	if normalized.UntilAt != nil {
		untilUTC := normalized.UntilAt.UTC()
		if !untilUTC.After(now.UTC()) || nextUTC.After(untilUTC) {
			return SkybotScheduleInput{}, time.Time{}, fmt.Errorf("%w: untilAt precedes next fire", ErrInvalid)
		}
		normalized.UntilAt = &untilUTC
	}
	return normalized, nextUTC, nil
}

func validateCronMinInterval(spec automation.CronSchedule, loc *time.Location, now time.Time, isPersonalSub bool) error {
	minSec := EffectiveIntervalSec(isPersonalSub, 0)
	prev, ok := spec.Next(now.UTC(), loc)
	if !ok {
		return fmt.Errorf("%w: cron never fires", ErrInvalid)
	}
	for range 8 {
		next, found := spec.Next(prev, loc)
		if !found {
			return nil
		}
		if int(next.Sub(prev).Seconds()) < minSec {
			return ErrScheduleIntervalTooShort
		}
		prev = next
	}
	return nil
}
