package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// Configuration discovery uses an isolated session and never calls Prompt.
func (m *Manager) configuration(w http.ResponseWriter, r *http.Request, generation uint64) {
	var input agentbotv1.ConfigurationRequest
	if decode(r, &input) != nil || input.RuntimeGeneration != generation || !validConfigurationRequest(input) {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if _, ok := m.cfg.Commands[input.RuntimeID]; !ok || !configurationRuntimeSupported(input) {
		http.Error(w, "runtime not installed", http.StatusConflict)
		return
	}
	value, err := m.readConfiguration(r.Context(), input)
	if err != nil {
		http.Error(w, "configuration unavailable", http.StatusConflict)
		return
	}
	event := sanitizeEvent(agentbotv1.Event{Kind: "configuration", Configuration: value}, []string{input.Model.APIKey})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(event.Configuration)
}

func validConfigurationRequest(input agentbotv1.ConfigurationRequest) bool {
	return validID(input.WorkspaceID) && validID(input.ConversationID) && validID(input.RequestID) && validID(input.RuntimeID) && validConfigurationModel(input)
}

func validConfigurationModel(input agentbotv1.ConfigurationRequest) bool {
	if input.LocalCLI != nil {
		return input.LocalCLI.Validate() == nil && input.LocalCLI.RuntimeID == input.RuntimeID && input.Model.Equal(agentbotv1.Model{ModelID: input.LocalCLI.ModelID})
	}
	return validateModel(input.Model) == nil
}

func configurationRuntimeSupported(input agentbotv1.ConfigurationRequest) bool {
	return input.LocalCLI != nil || agentruntime.Supports(input.RuntimeID, string(input.Model.Protocol))
}

func (m *Manager) readConfiguration(ctx context.Context, input agentbotv1.ConfigurationRequest) (configuration *agentbotv1.SessionConfiguration, err error) {
	ctx, finishAttempt, err := m.beginSidecarAttempt(ctx, input.WorkspaceID, input.ConversationID)
	if err != nil {
		return nil, err
	}
	var cleanupErr error
	defer func() { finishAttempt(cleanupErr) }()
	// 新会话的 configuration- 探测尚无持久父会话，仅打开只读配置会话，不调用 Prompt。
	if !strings.HasPrefix(input.ConversationID, "configuration-") {
		if err = m.authorizeConversation(ctx, input.WorkspaceID, input.ConversationID); err != nil {
			return nil, err
		}
	}
	m.mu.Lock()
	if m.closed || len(m.sidecars)+m.sidecarStarting >= m.cfg.MaxSidecarSessions {
		m.mu.Unlock()
		return nil, errors.New("configuration capacity unavailable")
	}
	m.sidecarStarting++
	m.mu.Unlock()
	if m.cfg.Activity != nil {
		defer m.cfg.Activity.Begin()()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rt, root, err := m.startSidecar(ctx, agentbotv1.SidecarRunRequest{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, RequestID: input.RequestID, RuntimeID: input.RuntimeID, RuntimeGeneration: input.RuntimeGeneration, Model: input.Model, LocalCLI: input.LocalCLI})
	if err != nil {
		return nil, err
	}
	defer func() { cleanupErr = m.closeConfigurationRuntime(rt, root); err = errors.Join(err, cleanupErr) }()
	if err := selectConfigurationModel(ctx, rt, input.Model.ModelID); err != nil {
		return nil, err
	}
	return workModeConfiguration(rt), nil
}

func (m *Manager) ReadConfiguration(ctx context.Context, input agentbotv1.ConfigurationRequest) (*agentbotv1.SessionConfiguration, error) {
	if !validConfigurationRequest(input) || input.RuntimeGeneration != m.cfg.Generation || !configurationRuntimeSupported(input) || len(m.cfg.Commands[input.RuntimeID]) == 0 {
		return nil, errors.New("configuration unavailable")
	}
	return m.readConfiguration(ctx, input)
}

func (m *Manager) closeConfigurationRuntime(rt *runtime, root string) error {
	killProcessGroup(rt.command)
	m.releaseSidecar(rt.command)
	<-rt.exited
	return m.removeSidecarRoot(root)
}

func selectConfigurationModel(ctx context.Context, rt *runtime, modelID string) error {
	return rt.session.ProbeModel(ctx, modelID)
}
