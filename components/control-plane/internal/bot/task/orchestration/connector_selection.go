package remotetask

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type taskConnectorSlot struct{ capabilityID, slot string }
type taskConnectorTarget struct {
	slots   []string
	headers map[string]string
	local   bool
}

func normalizeTaskConnectorSelections(values []taskcontract.ConnectorSelection) ([]taskcontract.ConnectorSelection, error) {
	if len(values) > 64 {
		return nil, fmt.Errorf("%w: too many Connector selections", executioncore.ErrInvalidIntent)
	}
	values = append([]taskcontract.ConnectorSelection(nil), values...)
	seen := map[taskConnectorSlot]bool{}
	for i := range values {
		v := &values[i]
		v.CapabilityID, v.Slot, v.ConnectorID = strings.TrimSpace(v.CapabilityID), strings.TrimSpace(v.Slot), strings.TrimSpace(v.ConnectorID)
		for _, field := range []string{v.CapabilityID, v.Slot, v.ConnectorID} {
			if field == "" || len(field) > 256 || strings.ContainsAny(field, "\x00\r\n") {
				return nil, fmt.Errorf("%w: invalid Connector selection", executioncore.ErrInvalidIntent)
			}
		}
		key := taskConnectorSlot{v.CapabilityID, v.Slot}
		if seen[key] {
			return nil, fmt.Errorf("%w: duplicate Connector slot", executioncore.ErrInvalidIntent)
		}
		seen[key] = true
	}
	slices.SortFunc(values, func(a, b taskcontract.ConnectorSelection) int {
		if n := strings.Compare(a.CapabilityID, b.CapabilityID); n != 0 {
			return n
		}
		return strings.Compare(a.Slot, b.Slot)
	})
	return values, nil
}

// resolveTaskConnectors 只解析本次明确选择，并把凭据放入对应 MCP 的租约材料。
// 恢复/重建同时匹配冻结引用与配置 revision；正常 OAuth 刷新不改变该绑定。
func (m *Manager) resolveTaskConnectors(ctx context.Context, request CreateRequest, resolution *CapabilityResolution, frozen *sandbox.CapabilityLock) error {
	selections, err := normalizeTaskConnectorSelections(request.ConnectorSelections)
	if err != nil {
		return err
	}
	targets := taskConnectorTargets(resolution.Lock)
	if err := validateTaskConnectorSlots(selections, targets, frozen); err != nil {
		return err
	}
	var bindings []sandbox.ConnectorBindingLock
	for _, selection := range selections {
		binding, err := m.resolveTaskConnector(ctx, request, selection, targets[selection.CapabilityID], resolution, frozen)
		if err != nil {
			return err
		}
		bindings = append(bindings, binding)
	}
	resolution.Lock.ConnectorBindings = bindings
	return nil
}

func taskConnectorTargets(lock sandbox.CapabilityLock) map[string]taskConnectorTarget {
	targets := map[string]taskConnectorTarget{}
	for _, mcp := range lock.LocalMCP {
		targets[mcp.ID] = taskConnectorTarget{slots: mcp.ConnectorSlots, local: true}
	}
	for _, mcp := range lock.RemoteMCP {
		if !mcp.MCPGateway {
			targets[mcp.ID] = taskConnectorTarget{slots: mcp.ConnectorSlots, headers: mcp.CredentialHeaders}
		}
	}
	return targets
}

func validateTaskConnectorSlots(selections []taskcontract.ConnectorSelection, targets map[string]taskConnectorTarget, frozen *sandbox.CapabilityLock) error {
	chosen := map[taskConnectorSlot]string{}
	for _, selection := range selections {
		if !slices.Contains(targets[selection.CapabilityID].slots, selection.Slot) {
			return fmt.Errorf("%w: selected Connector slot is not declared by the MCP", taskcontract.ErrTaskCredentialsRequired)
		}
		chosen[taskConnectorSlot{selection.CapabilityID, selection.Slot}] = selection.ConnectorID
	}
	for id, target := range targets {
		for _, slot := range target.slots {
			if chosen[taskConnectorSlot{id, slot}] == "" {
				return fmt.Errorf("%w: MCP %s requires an explicit Connector for slot %s", taskcontract.ErrTaskCredentialsRequired, id, slot)
			}
		}
	}
	return validateFrozenTaskConnectors(chosen, frozen)
}

func validateFrozenTaskConnectors(chosen map[taskConnectorSlot]string, frozen *sandbox.CapabilityLock) error {
	if frozen != nil {
		if len(frozen.ConnectorBindings) != len(chosen) {
			return fmt.Errorf("%w: frozen Connector selection changed", taskcontract.ErrTaskCredentialsRequired)
		}
		for _, binding := range frozen.ConnectorBindings {
			if chosen[taskConnectorSlot{binding.CapabilityID, binding.Slot}] != binding.ConnectorID {
				return fmt.Errorf("%w: frozen Connector selection changed", taskcontract.ErrTaskCredentialsRequired)
			}
		}
	}
	return nil
}

func (m *Manager) resolveTaskConnector(ctx context.Context, request CreateRequest, selection taskcontract.ConnectorSelection, target taskConnectorTarget, resolution *CapabilityResolution, frozen *sandbox.CapabilityLock) (sandbox.ConnectorBindingLock, error) {
	if m.resolveSelectedConnector == nil {
		return sandbox.ConnectorBindingLock{}, errors.New("selected Connector resolution is unavailable")
	}
	connection, material, err := m.resolveSelectedConnector(ctx, request.CreatedByUserID, request.WorkspaceID, selection.ConnectorID)
	defer func() {
		for _, value := range material {
			clear(value)
		}
	}()
	if err != nil {
		return sandbox.ConnectorBindingLock{}, taskConnectorResolutionError(err)
	}
	binding := sandbox.ConnectorBindingLock{CapabilityID: selection.CapabilityID, Slot: selection.Slot, ConnectorID: connection.ID, Revision: connection.Revision}
	if err := validateSelectedTaskConnectorMaterial(selection.ConnectorID, connection, material); err != nil {
		return binding, err
	}
	if frozen != nil && !slices.Contains(frozen.ConnectorBindings, binding) {
		return binding, fmt.Errorf("%w: selected Connector configuration changed", taskcontract.ErrTaskCredentialsRequired)
	}
	if !target.local && !headerUsesEnvironment(target.headers, connection.EnvironmentName) {
		return binding, fmt.Errorf("%w: selected Connector does not match the MCP credential binding", taskcontract.ErrTaskCredentialsRequired)
	}
	return binding, mergeTaskConnectorSecret(resolution, selection.CapabilityID, connection.EnvironmentName, material[connection.EnvironmentName])
}

func mergeTaskConnectorSecret(resolution *CapabilityResolution, capabilityID, environment string, value []byte) error {
	if resolution.MCPSecrets == nil {
		resolution.MCPSecrets = map[string]sandbox.SecretMaterial{}
	}
	if resolution.MCPSecrets[capabilityID] == nil {
		resolution.MCPSecrets[capabilityID] = sandbox.SecretMaterial{}
	}
	secrets := resolution.MCPSecrets[capabilityID]
	if previous := secrets[environment]; len(previous) > 0 && !bytes.Equal(previous, value) {
		return fmt.Errorf("%w: conflicting MCP credentials", taskcontract.ErrTaskCredentialsRequired)
	}
	secrets[environment] = append([]byte(nil), value...)
	return nil
}

func headerUsesEnvironment(headers map[string]string, environment string) bool {
	for _, name := range headers {
		if name == environment {
			return true
		}
	}
	return false
}

func taskConnectorResolutionError(err error) error {
	for _, cause := range []error{customconnector.ErrForbidden, customconnector.ErrNotFound, customconnector.ErrAuthorization, customconnector.ErrSecretUnavailable} {
		if errors.Is(err, cause) {
			return fmt.Errorf("%w: selected Connector is unavailable", taskcontract.ErrTaskCredentialsRequired)
		}
	}
	return err
}

func validateSelectedTaskConnectorMaterial(id string, connection customconnector.SelectedConnection, material sandbox.SecretMaterial) error {
	if connection.ID != id || connection.Revision == 0 || connection.EnvironmentName == "" || len(material) != 1 || len(material[connection.EnvironmentName]) == 0 {
		return fmt.Errorf("%w: invalid selected Connector material", taskcontract.ErrTaskCredentialsRequired)
	}
	return nil
}
