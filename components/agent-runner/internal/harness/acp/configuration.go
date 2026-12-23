package acpharness

import (
	"context"
	"errors"
	"sync"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	acp "github.com/coder/acp-go-sdk"
)

// Configuration 是现有 owner 内嵌的会话配置状态，不拥有进程或第二份会话注册。
// Mu 保护原生通知与配置请求的并发更新；初始化后不得按值复制。
type Configuration struct {
	Mu               sync.Mutex
	Options          []acp.SessionConfigOption
	ThinkingDefaults map[string]string
	Modes            *acp.SessionModeState
}

func SelectOptions(v acp.SessionConfigSelectOptions) []acp.SessionConfigSelectOption {
	if v.Ungrouped != nil {
		return *v.Ungrouped
	}
	var out []acp.SessionConfigSelectOption
	if v.Grouped != nil {
		for _, g := range *v.Grouped {
			out = append(out, g.Options...)
		}
	}
	return out
}

// SelectActionMode 应用既有审批模式；缺少保守模式时明确拒绝。
func (rt *Configuration) SelectActionMode(ctx context.Context, client *acp.ClientSideConnection, sessionID, runtimeID, actionMode string) error {
	requested, apply := approvalModeValue(runtimeID, actionMode)
	if !apply {
		return nil
	}
	options, _ := rt.Snapshot()
	option := configOption(options, "mode")
	if option == nil {
		return errors.New("ACP runtime does not expose an approval mode")
	}
	if !SupportsConfigValue(option, requested) {
		return errors.New("ACP runtime lacks a conservative approval mode")
	}
	if option.CurrentValue == requested {
		return nil
	}
	return rt.applyOption(ctx, client, sessionID, option.Id, requested, "ACP runtime did not apply approval mode")
}

func approvalModeValue(runtimeID, actionMode string) (acp.SessionConfigValueId, bool) {
	value, apply := agentruntime.ApprovalModeValue(runtimeID, actionMode)
	return acp.SessionConfigValueId(value), apply
}

func configOption(options []acp.SessionConfigOption, category string) *acp.SessionConfigOptionSelect {
	for _, option := range options {
		if option.Select == nil {
			continue
		}
		if string(option.Select.Id) == category || option.Select.Category != nil && string(*option.Select.Category) == category {
			return option.Select
		}
	}
	return nil
}

func (rt *Configuration) applyOption(ctx context.Context, client *acp.ClientSideConnection, sessionID string, id acp.SessionConfigId, value acp.SessionConfigValueId, failure string) error {
	out, err := client.SetSessionConfigOption(ctx, acp.SetSessionConfigOptionRequest{ValueId: &acp.SetSessionConfigOptionValueId{SessionId: acp.SessionId(sessionID), ConfigId: id, Value: value}})
	if err != nil {
		return err
	}
	rt.Mu.Lock()
	rt.Options = out.ConfigOptions
	selected := ConfigValueSelected(rt.Options, id, value)
	rt.Mu.Unlock()
	if !selected {
		return errors.New(failure)
	}
	return nil
}

func ConfigValueSelected(options []acp.SessionConfigOption, configID acp.SessionConfigId, value acp.SessionConfigValueId) bool {
	for _, option := range options {
		if option.Select != nil && option.Select.Id == configID {
			return option.Select.CurrentValue == value
		}
	}
	return false
}

// WorkModeOption 解释厂商模式类别，DSH 不伪造规划选项。
func WorkModeOption(options []acp.SessionConfigOption, runtimeID string) *acp.SessionConfigOptionSelect {
	switch runtimeID {
	case "codex":
		return configOption(options, "collaboration_mode")
	case "claude", "pi", "qwen":
		return configOption(options, "mode")
	default:
		return nil
	}
}

func (rt *Configuration) Snapshot() ([]acp.SessionConfigOption, *acp.SessionModeState) {
	rt.Mu.Lock()
	defer rt.Mu.Unlock()
	options := append([]acp.SessionConfigOption(nil), rt.Options...)
	var modes *acp.SessionModeState
	if rt.Modes != nil {
		copy := *rt.Modes
		copy.AvailableModes = append([]acp.SessionMode(nil), rt.Modes.AvailableModes...)
		modes = &copy
	}
	return options, modes
}

func SupportsConfigValue(option *acp.SessionConfigOptionSelect, value acp.SessionConfigValueId) bool {
	if option == nil {
		return false
	}
	for _, candidate := range SelectOptions(option.Options) {
		if candidate.Value == value {
			return true
		}
	}
	return false
}

func (rt *Configuration) Public(runtimeID string) *agentbotv1.SessionConfiguration {
	options, modes := rt.Snapshot()
	current := "default"
	if option := WorkModeOption(options, runtimeID); option != nil && option.CurrentValue == "plan" {
		current = "plan"
	} else if option == nil && modes != nil && modes.CurrentModeId == "plan" {
		current = "plan"
	}
	configuration := &agentbotv1.SessionConfiguration{
		WorkModes:       []agentbotv1.WorkModeOption{{ID: "default", Name: "执行"}},
		CurrentWorkMode: current,
		Thinking:        runtimeThinkingConfiguration(rt, options),
	}
	if SupportsConfigValue(WorkModeOption(options, runtimeID), "plan") {
		configuration.WorkModes = append(configuration.WorkModes, agentbotv1.WorkModeOption{ID: "plan", Name: "规划"})
	} else if modes != nil {
		for _, mode := range modes.AvailableModes {
			if mode.Id == "plan" {
				configuration.WorkModes = append(configuration.WorkModes, agentbotv1.WorkModeOption{ID: "plan", Name: "规划"})
				break
			}
		}
	}
	return configuration
}

// SelectWorkMode 保持原生选项优先、旧 modes 回退及 Claude 审批模式恢复语义。
func (rt *Configuration) SelectWorkMode(ctx context.Context, client *acp.ClientSideConnection, sessionID, runtimeID, workMode string) error {
	if workMode == "" {
		workMode = "default"
	}
	options, modes := rt.Snapshot()
	option := WorkModeOption(options, runtimeID)
	if workMode == "default" && runtimeID == "claude" {
		return nil
	}
	if option == nil {
		return rt.selectNativeWorkMode(ctx, client, sessionID, modes, workMode)
	}
	requested := acp.SessionConfigValueId(workMode)
	if !SupportsConfigValue(option, requested) {
		return errors.New("ACP runtime does not offer requested work mode")
	}
	if option.CurrentValue == requested {
		return nil
	}
	return rt.applyOption(ctx, client, sessionID, option.Id, requested, "ACP runtime did not apply work mode")
}

func (rt *Configuration) selectNativeWorkMode(ctx context.Context, client *acp.ClientSideConnection, sessionID string, modes *acp.SessionModeState, workMode string) error {
	if modes == nil {
		return unavailableWorkMode(workMode)
	}
	for _, mode := range modes.AvailableModes {
		if mode.Id != acp.SessionModeId(workMode) {
			continue
		}
		if modes.CurrentModeId == mode.Id {
			return nil
		}
		if _, err := client.SetSessionMode(ctx, acp.SetSessionModeRequest{SessionId: acp.SessionId(sessionID), ModeId: mode.Id}); err != nil {
			return err
		}
		rt.Mu.Lock()
		if rt.Modes != nil {
			rt.Modes.CurrentModeId = mode.Id
		}
		rt.Mu.Unlock()
		return nil
	}
	return unavailableWorkMode(workMode)
}

func unavailableWorkMode(workMode string) error {
	if workMode == "default" {
		return nil
	}
	return errors.New("ACP runtime does not expose planning mode")
}
