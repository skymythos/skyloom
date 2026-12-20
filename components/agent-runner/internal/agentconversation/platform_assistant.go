package agentconversation

import (
	"encoding/json"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func validPlatformEventType(kind string) bool {
	switch kind {
	case "design.change.applied", "design.change.pending", "design.change.conflict", "question.requested", "thread.publication", "skybot.schedule.updated", api.RuntimeUsageEventType, native.PlatformAssistantDelegationEventType, clibroker.AuthorizationRequiredEventType:
		return true
	default:
		return false
	}
}

func validatePlatformEvent(event api.Event) error {
	if !validPlatformEventType(event.Type) || len(event.Data) > 256<<10 || !json.Valid(event.Data) {
		return ErrInvalid
	}
	if err := validateThreadPublicationEvent(event); err != nil {
		return err
	}
	if err := validateSkybotScheduleUpdatedEvent(event); err != nil {
		return err
	}
	if event.Type == clibroker.AuthorizationRequiredEventType {
		var required clibroker.AuthorizationRequired
		if json.Unmarshal(event.Data, &required) != nil || !required.Valid() {
			return ErrInvalid
		}
	}
	return validateAssistantDelegationEvent(event)
}

func validateSkybotScheduleUpdatedEvent(event api.Event) error {
	if event.Type != "skybot.schedule.updated" {
		return nil
	}
	var payload struct {
		Action    string `json:"action"`
		Cancelled bool   `json:"cancelled"`
		Deleted   bool   `json:"deleted"`
		Schedule  *struct {
			ID string `json:"id"`
		} `json:"schedule"`
	}
	if json.Unmarshal(event.Data, &payload) != nil {
		return ErrInvalid
	}
	switch payload.Action {
	case "create", "update", "pause", "resume", "complete", "delete", "run_now", "report":
	default:
		return ErrInvalid
	}
	if !payload.Cancelled && (payload.Schedule == nil || payload.Schedule.ID == "") {
		return ErrInvalid
	}
	return nil
}

// validateAssistantDelegationEvent 允许受信平台在运行中的 Turn 写入有界诊断回执。
// malformed/超大报告被拒绝；不会借此入口执行诊断或任务命令。
func validateAssistantDelegationEvent(event api.Event) error {
	if event.Type != native.PlatformAssistantDelegationEventType {
		return nil
	}
	var receipt native.PlatformAssistantReceipt
	if json.Unmarshal(event.Data, &receipt) != nil || !receipt.Valid() {
		return ErrInvalid
	}
	return nil
}
