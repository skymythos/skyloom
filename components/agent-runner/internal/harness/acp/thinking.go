package acpharness

import (
	"context"
	"errors"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

// Permission and model options cannot be selected through the thinking port.
func ThinkingOption(options []acp.SessionConfigOption) *acp.SessionConfigOptionSelect {
	for _, option := range options {
		if option.Select != nil && option.Select.Category != nil && *option.Select.Category == acp.SessionConfigOptionCategoryThoughtLevel {
			return option.Select
		}
	}
	return nil
}

func ThinkingConfiguration(options []acp.SessionConfigOption, defaults map[string]string) *agentbotv1.ThinkingConfiguration {
	option := ThinkingOption(options)
	if !ValidThoughtOption(option) {
		return nil
	}
	values := SelectOptions(option.Options)
	if len(values) == 0 || len(values) > 32 {
		return nil
	}
	result := &agentbotv1.ThinkingConfiguration{ConfigID: string(option.Id), Name: option.Name, CurrentValue: string(option.CurrentValue), DefaultValue: string(option.CurrentValue)}
	if value, ok := defaults[result.ConfigID]; ok {
		result.DefaultValue = value
	}
	seen := map[string]bool{}
	for _, value := range values {
		if seen[string(value.Value)] || !ValidThoughtValue(value) {
			return nil
		}
		seen[string(value.Value)] = true
		entry := agentbotv1.ThinkingOption{Value: string(value.Value), Name: value.Name}
		if value.Description != nil {
			entry.Description = *value.Description
		}
		result.Options = append(result.Options, entry)
	}
	if !ThoughtDefaultsSupported(seen, result) {
		return nil
	}
	return result
}

func (rt *Configuration) SelectThinking(ctx context.Context, client *acp.ClientSideConnection, sessionID string, selection *agentbotv1.ThinkingSelection) error {
	if selection == nil {
		return nil
	}
	if !ValidThoughtSelection(selection) {
		return errors.New("invalid thinking selection")
	}
	options, _ := rt.Snapshot()
	option := ThinkingOption(options)
	value := acp.SessionConfigValueId(selection.Value)
	if !MatchingThoughtOption(option, selection) {
		return errors.New("native thinking option unavailable")
	}
	rt.Mu.Lock()
	if rt.ThinkingDefaults == nil {
		rt.ThinkingDefaults = map[string]string{}
	}
	if _, ok := rt.ThinkingDefaults[selection.ConfigID]; !ok {
		rt.ThinkingDefaults[selection.ConfigID] = string(option.CurrentValue)
	}
	rt.Mu.Unlock()
	if option.CurrentValue == value {
		return nil
	}
	updated, err := client.SetSessionConfigOption(ctx, acp.SetSessionConfigOptionRequest{ValueId: &acp.SetSessionConfigOptionValueId{SessionId: acp.SessionId(sessionID), ConfigId: option.Id, Value: value}})
	if err != nil {
		return err
	}
	rt.Mu.Lock()
	rt.Options = updated.ConfigOptions
	selected := ConfigValueSelected(rt.Options, option.Id, value)
	rt.Mu.Unlock()
	if !selected {
		return errors.New("native runtime did not apply thinking selection")
	}
	return nil
}

func runtimeThinkingConfiguration(rt *Configuration, options []acp.SessionConfigOption) *agentbotv1.ThinkingConfiguration {
	rt.Mu.Lock()
	defer rt.Mu.Unlock()
	return ThinkingConfiguration(options, rt.ThinkingDefaults)
}

func ValidThoughtOption(option *acp.SessionConfigOptionSelect) bool {
	return option != nil && len(option.Id) > 0 && len(option.Id) <= 128 && len(option.Name) <= 256
}
func ValidThoughtValue(value acp.SessionConfigSelectOption) bool {
	return len(value.Value) > 0 && len(value.Value) <= 128 && len(value.Name) > 0 && len(value.Name) <= 256 && (value.Description == nil || len(*value.Description) <= 2048)
}

func ValidThoughtSelection(value *agentbotv1.ThinkingSelection) bool {
	return strings.TrimSpace(value.ConfigID) != "" && value.Value != "" && len(value.ConfigID) <= 128 && len(value.Value) <= 128
}

func ThoughtDefaultsSupported(seen map[string]bool, value *agentbotv1.ThinkingConfiguration) bool {
	return seen[value.CurrentValue] && seen[value.DefaultValue]
}
func MatchingThoughtOption(option *acp.SessionConfigOptionSelect, selection *agentbotv1.ThinkingSelection) bool {
	return option != nil && string(option.Id) == selection.ConfigID && SupportsConfigValue(option, acp.SessionConfigValueId(selection.Value))
}
