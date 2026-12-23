package acpharness

import (
	"context"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

// PublicConfiguration shares CLI-specific option interpretation with Task.
func PublicConfiguration(runtimeID string, options []acp.SessionConfigOption, modes *acp.SessionModeState) *native.SessionConfiguration {
	configuration := &Configuration{Options: options, Modes: modes}
	return configuration.Public(runtimeID)
}

// ApplyComposerConfiguration accepts logical permission/mode choices and only
// canonical thought_level values. It cannot set arbitrary ACP configuration.
func ApplyComposerConfiguration(ctx context.Context, client *acp.ClientSideConnection, sessionID, runtimeID string, options []acp.SessionConfigOption, modes *acp.SessionModeState, selection *native.ComposerSelection) ([]acp.SessionConfigOption, error) {
	if selection == nil {
		return options, nil
	}
	if !ValidComposerActionMode(selection.ActionMode) {
		return nil, errors.New("unknown composer approval mode")
	}
	rt := &Configuration{Options: options, Modes: modes}
	if selection.ActionMode != "" {
		if err := rt.SelectActionMode(ctx, client, sessionID, runtimeID, selection.ActionMode); err != nil {
			return nil, err
		}
	}
	if selection.WorkMode != "" {
		if err := rt.SelectWorkMode(ctx, client, sessionID, runtimeID, selection.WorkMode); err != nil {
			return nil, err
		}
	}
	if err := rt.SelectThinking(ctx, client, sessionID, selection.Thinking); err != nil {
		return nil, err
	}
	return rt.Options, nil
}

func ValidComposerActionMode(mode string) bool {
	switch mode {
	case "", "confirm_each", "smart_approval", "automatic":
		return true
	default:
		return false
	}
}
