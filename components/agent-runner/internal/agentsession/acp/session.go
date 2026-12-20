package acpbot

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	acp "github.com/coder/acp-go-sdk"
)

type Session struct {
	runtimeID, protocol, id string
	subscription            bool
	current                 func() *port.Turn
	client                  *acp.ClientSideConnection
	capabilities            acp.AgentCapabilities
	configuration           harness.Configuration
}

func (s *Session) ID() string      { return s.id }
func (s *Session) CanResume() bool { return harness.CanResumeACP(s.capabilities) }
func (s *Session) Configuration() *native.SessionConfiguration {
	return s.configuration.Public(s.runtimeID)
}
func (s *Session) SelectActionMode(ctx context.Context, value string) error {
	return s.configuration.SelectActionMode(ctx, s.client, s.id, s.runtimeID, value)
}
func (s *Session) SelectWorkMode(ctx context.Context, value string) error {
	return s.configuration.SelectWorkMode(ctx, s.client, s.id, s.runtimeID, value)
}
func (s *Session) SelectThinking(ctx context.Context, value *native.ThinkingSelection) error {
	return s.configuration.SelectThinking(ctx, s.client, s.id, value)
}
func (s *Session) Cancel(ctx context.Context) error {
	return s.client.Cancel(ctx, acp.CancelNotification{SessionId: acp.SessionId(s.id)})
}
func (s *Session) Prompt(ctx context.Context, text string) (port.Result, error) {
	meta := map[string]any{}
	if s.current != nil {
		if turn := s.current(); turn != nil {
			meta["fusion.io/turnId"] = turn.ID
		}
	}
	out, err := s.client.Prompt(ctx, acp.PromptRequest{Meta: meta, SessionId: acp.SessionId(s.id), Prompt: []acp.ContentBlock{acp.TextBlock(text)}})
	options, modes := s.configuration.Snapshot()
	option := harness.WorkModeOption(options, s.runtimeID)
	planning := option != nil && option.CurrentValue == "plan" || modes != nil && modes.CurrentModeId == "plan"
	result := port.Result{Planning: planning, Status: string(out.StopReason), Completed: out.StopReason == acp.StopReasonEndTurn, Cancelled: out.StopReason == acp.StopReasonCancelled}
	if failure, active := activeSessionFailureEvent(out.Meta, result.Status); active {
		result.Failure = &failure
	}
	if out.Usage != nil {
		result.RawUsage, _ = json.Marshal(out.Usage)
		result.HasUsage = true
		result.InputTokens = out.Usage.InputTokens
		result.OutputTokens = out.Usage.OutputTokens
	}
	return result, err
}
func (s *Session) SelectModel(ctx context.Context, model string, initial bool) error {
	options, _ := s.configuration.Snapshot()
	for _, opt := range options {
		if !isModelConfiguration(opt) {
			continue
		}
		return s.selectOfferedModel(ctx, opt, model, initial)
	}
	if !initial || (s.runtimeID == "qwen" && s.subscription) {
		return errors.New("ACP runtime does not expose model switching")
	}
	return nil
}
func (s *Session) selectOfferedModel(ctx context.Context, opt acp.SessionConfigOption, model string, initial bool) error {
	value := acp.SessionConfigValueId(agentruntime.ModelValueForRoute(s.runtimeID, model, s.protocol, s.subscription))
	if s.runtimeID == "qwen" && opt.Select.CurrentValue == value && harness.SupportsConfigValue(opt.Select, value) {
		return nil
	}
	if harness.SupportsConfigValue(opt.Select, value) {
		out, err := s.client.SetSessionConfigOption(ctx, acp.SetSessionConfigOptionRequest{ValueId: &acp.SetSessionConfigOptionValueId{SessionId: acp.SessionId(s.id), ConfigId: opt.Select.Id, Value: value}})
		if err != nil {
			return err
		}
		s.configuration.Mu.Lock()
		s.configuration.Options = out.ConfigOptions
		s.configuration.Mu.Unlock()
		if agentruntime.RequiresExactModel(s.runtimeID) && !harness.ConfigValueSelected(out.ConfigOptions, opt.Select.Id, value) {
			return errors.New("ACP runtime did not retain the frozen model route")
		}
		return nil
	}
	if initial && !agentruntime.RequiresExactModel(s.runtimeID) {
		return nil
	}
	return errors.New("requested model is not offered by ACP runtime")
}
func (s *Session) ProbeModel(ctx context.Context, model string) error {
	if model == "" {
		return nil
	}
	options, _ := s.configuration.Snapshot()
	for _, option := range options {
		if !isModelConfiguration(option) {
			continue
		}
		value := acp.SessionConfigValueId(agentruntime.ModelValueForRoute(s.runtimeID, model, s.protocol, s.subscription))
		if option.Select.CurrentValue == value {
			return nil
		}
		if !harness.SupportsConfigValue(option.Select, value) {
			return errors.New("native configuration model unavailable")
		}
		out, err := s.client.SetSessionConfigOption(ctx, acp.SetSessionConfigOptionRequest{ValueId: &acp.SetSessionConfigOptionValueId{SessionId: acp.SessionId(s.id), ConfigId: option.Select.Id, Value: value}})
		if err != nil {
			return err
		}
		if !harness.ConfigValueSelected(out.ConfigOptions, option.Select.Id, value) {
			return errors.New("native configuration model was not applied")
		}
		s.configuration.Mu.Lock()
		s.configuration.Options = out.ConfigOptions
		s.configuration.Mu.Unlock()
		return nil
	}
	return nil
}
func isModelConfiguration(option acp.SessionConfigOption) bool {
	return option.Select != nil && (option.Select.Id == "model" || option.Select.Category != nil && *option.Select.Category == "model")
}
