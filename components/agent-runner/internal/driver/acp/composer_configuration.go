package acpdriver

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

type composerConfigurationCache struct {
	mu     sync.Mutex
	values map[string]*native.SessionConfiguration
}

// Probe on the same authenticated adapter, using an isolated session and cwd.
// Configuration reads never call Prompt or mutate the active session.
func (d *Driver) ReadConfiguration(ctx context.Context, taskID, nodeID, sessionID string, model dagrun.ModelSelection) (*native.SessionConfiguration, error) {
	session, err := d.sessionForModel(ctx, taskID, nodeID, sessionID, model)
	if err != nil {
		return nil, err
	}
	session.composerCache.mu.Lock()
	defer session.composerCache.mu.Unlock()
	if cached := session.composerCache.values[model.ModelID]; cached != nil {
		return cached, nil
	}
	if len(session.composerCache.values) >= 32 {
		return nil, agentdriver.ErrSessionModelUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cwd, err := os.MkdirTemp("", "fusion-composer-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(cwd) }()
	created, err := session.client.NewSession(ctx, acp.NewSessionRequest{Cwd: cwd, McpServers: []acp.McpServer{}})
	if err != nil || created.SessionId == "" {
		return nil, errors.New("native configuration unavailable")
	}
	defer func() {
		closeCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		_ = session.client.Cancel(closeCtx, acp.CancelNotification{SessionId: created.SessionId})
	}()

	// Select on the probe, then read its returned option set explicitly.
	options := created.ConfigOptions
	if model.Source != "local_cli" {
		options, err = selectedProbeOptions(ctx, session.client, created, agentruntime.ModelValueForRoute(session.runtimeID, model.ModelID, model.Protocol, false))
	}
	if err != nil {
		return nil, err
	}
	configuration := harness.PublicConfiguration(session.runtimeID, options, created.Modes)
	if session.composerCache.values == nil {
		session.composerCache.values = map[string]*native.SessionConfiguration{}
	}
	session.composerCache.values[model.ModelID] = configuration
	d.emit(dagrun.Event{TaskID: taskID, WorkNodeID: nodeID, SessionID: sessionID, Attempt: session.attempt, Type: "session.configuration.discovered", Data: eventData(map[string]any{"model": model, "configuration": configuration})})
	return configuration, nil
}

func selectedProbeOptions(ctx context.Context, client *acp.ClientSideConnection, created acp.NewSessionResponse, modelID string) ([]acp.SessionConfigOption, error) {
	option, ok := modelOption(created.ConfigOptions)
	if !ok {
		return created.ConfigOptions, nil
	}
	result, err := client.SetSessionConfigOption(ctx, acp.SetSessionConfigOptionRequest{ValueId: &acp.SetSessionConfigOptionValueId{SessionId: created.SessionId, ConfigId: option.Id, Value: acp.SessionConfigValueId(modelID)}})
	if err != nil {
		return nil, err
	}
	selected, ok := modelOption(result.ConfigOptions)
	if !ok || string(selected.CurrentValue) != modelID {
		return nil, agentdriver.ErrSessionModelUnavailable
	}
	return result.ConfigOptions, nil
}

func (d *Driver) applyComposer(ctx context.Context, session *activeSession, model dagrun.ModelSelection) error {
	if d.config.ValidateExecution != nil {
		if err := d.config.ValidateExecution(ctx); err != nil {
			return err
		}
	}
	session.configMu.Lock()
	defer session.configMu.Unlock()
	options, err := harness.ApplyComposerConfiguration(ctx, session.client, session.id, session.runtimeID, session.configuration.ConfigOptions, session.configuration.Modes, model.Composer)
	if err != nil {
		return errors.New("native composer configuration unavailable")
	}
	session.configuration.ConfigOptions = options
	return nil
}

func selectCurrentComposerModel(ctx context.Context, session *activeSession, model dagrun.ModelSelection) error {
	if model.Source == "local_cli" {
		return nil
	}
	session.configMu.Lock()
	defer session.configMu.Unlock()
	modelValue := agentruntime.ModelValueForRoute(session.runtimeID, model.ModelID, model.Protocol, false)
	if err := selectSessionModel(ctx, session.client, session.configuration, modelValue, true); err != nil {
		return err
	}
	options, err := selectedProbeOptions(ctx, session.client, session.configuration, modelValue)
	if err == nil {
		session.configuration.ConfigOptions = options
	}
	return err
}
