package acpdriver

import (
	"context"
	"reflect"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	acp "github.com/coder/acp-go-sdk"
)

func supportsModelSelection(session acp.NewSessionResponse) bool {
	option, ok := modelOption(session.ConfigOptions)
	return ok && len(selectOptions(option.Options)) > 1
}

// Validate against the injected credential boundary as well as ACP's offered
// models. A model override never replaces credentials or the runtime executable.
func validateSessionModel(session *activeSession, selection dagrun.ModelSelection) error {
	session.configMu.Lock()
	defer session.configMu.Unlock()
	initial := session.initial
	if initial.Source == "local_cli" && selection.Source == "local_cli" && sameLocalModel(initial, selection) {
		return nil
	}
	if selection.Source == "local_cli" || initial.Source == "local_cli" || selection.LocalCLI != nil || selection.GatewayID == "" || selection.Profile == "" || selection.ModelID == "" ||
		selection.GatewayID != initial.GatewayID || selection.GatewayRevision != initial.GatewayRevision || selection.CredentialRevision != initial.CredentialRevision || selection.ProviderID != initial.ProviderID || selection.Protocol != initial.Protocol {
		return agentdriver.ErrSessionModelUnavailable
	}
	option, ok := modelOption(session.configuration.ConfigOptions)
	if !ok {
		return agentdriver.ErrSessionModelUnavailable
	}
	for _, candidate := range selectOptions(option.Options) {
		if string(candidate.Value) == agentruntime.ModelValueForRoute(session.runtimeID, selection.ModelID, selection.Protocol, false) {
			return nil
		}
	}
	return agentdriver.ErrSessionModelUnavailable
}

// ValidateSessionModel allows the supervisor to reject an incompatible choice
// before accepting the message into its existing FIFO. Delivery validates again.
func (d *Driver) ValidateSessionModel(ctx context.Context, taskID, workNodeID, sessionID string, selection dagrun.ModelSelection) error {
	_, err := d.sessionForModel(ctx, taskID, workNodeID, sessionID, selection)
	return err
}

func (d *Driver) sessionForModel(ctx context.Context, taskID, workNodeID, sessionID string, selection dagrun.ModelSelection) (*activeSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.RLock()
	session := d.sessions[sessionKey(taskID, workNodeID)]
	d.mu.RUnlock()
	if session == nil {
		return nil, agentdriver.ErrSessionNotRunning
	}
	if session.id != sessionID {
		return nil, agentdriver.ErrSessionChanged
	}
	if err := validateSessionModel(session, selection); err != nil {
		return nil, err
	}
	return session, nil
}

func (d *Driver) SendWithModel(ctx context.Context, taskID, workNodeID, sessionID, message string, selection dagrun.ModelSelection, force bool) error {
	if strings.TrimSpace(message) == "" {
		return agentdriver.ErrSessionModelUnavailable
	}
	session, err := d.sessionForModel(ctx, taskID, workNodeID, sessionID, selection)
	if err != nil {
		return err
	}
	if force {
		if session.interruptQuestions != nil {
			session.interruptQuestions()
		}
		if err := session.client.Cancel(ctx, acp.CancelNotification{SessionId: acp.SessionId(session.id)}); err != nil {
			return err
		}
	}
	// A cancelled Prompt waits for its follow-up; no model is changed while the
	// previous Prompt is still executing.
	selection = selection.Clone()
	select {
	case session.queued <- sessionMessage{text: strings.TrimSpace(message), model: &selection}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func offeredModelIDs(session acp.NewSessionResponse, runtimeID string) []string {
	option, ok := modelOption(session.ConfigOptions)
	if !ok {
		return nil
	}
	ids := make([]string, 0)
	for _, candidate := range selectOptions(option.Options) {
		id, valid := agentruntime.ModelID(runtimeID, string(candidate.Value))
		if !valid {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func sameLocalModel(left, right dagrun.ModelSelection) bool {
	left.Composer = nil
	right.Composer = nil
	return reflect.DeepEqual(left, right)
}
