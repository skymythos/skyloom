package remotetask

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/managedrunner"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (m *Manager) LookupSandboxWorkspace(clusterID, sandboxID string) (string, string, bool) {
	sbID := strings.TrimSpace(sandboxID)
	if m == nil || sbID == "" {
		return "", "", false
	}
	cluster := strings.TrimSpace(clusterID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, record := range m.records {
		if sandboxMatchesTaskRecord(record, cluster, sbID) {
			return record.WorkspaceID, record.Request.CreatedByUserID, true
		}
	}
	return "", "", false
}

func sandboxMatchesTaskRecord(record persistedRecord, cluster, sbID string) bool {
	if record.SandboxDeleted {
		return false
	}
	recCluster, e2bID, parsed := managedrunner.ParseEndpoint(record.Sandbox.Endpoint)
	if recCluster == "" {
		recCluster = strings.TrimSpace(record.Sandbox.ProviderInstanceID)
	}
	if cluster != "" && recCluster != cluster {
		return false
	}
	propE2B := strings.TrimSpace(record.Sandbox.Properties["e2b_sandbox_id"])
	return record.SandboxID == sbID || (propE2B != "" && propE2B == sbID) || (parsed && e2bID == sbID)
}

var ErrSandboxRouteUnavailable = taskcontract.ErrSandboxRouteUnavailable

type SandboxRoute struct {
	Upstream          string
	UpstreamBearer    string
	UpstreamRouteID   string
	RuntimeGeneration uint64
}

// ResolveSandboxRoute resolves a browser capability to the current Runner web
// listener only after checking the persisted generation and live Provider
// state. Pod addresses and credentials never enter the browser grant.
func (m *Manager) ResolveSandboxRoute(ctx context.Context, workspaceID, taskID string, runtimeGeneration uint64) (SandboxRoute, error) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	value := m.routes[taskID]
	m.mu.RUnlock()
	if !exists || value == nil || record.WorkspaceID != workspaceID || runtimeGeneration == 0 || uint64(record.RuntimeGeneration) != runtimeGeneration || record.Lost || record.SandboxDeleted {
		return SandboxRoute{}, ErrSandboxRouteUnavailable
	}
	value.mu.RLock()
	handle, lost, archived, deleting := value.sandbox, value.lost, value.archived, value.deleting
	value.mu.RUnlock()
	if lost || archived || deleting {
		return SandboxRoute{}, ErrSandboxRouteUnavailable
	}
	status, err := m.provider.Get(ctx, handle)
	if err != nil || !status.Ready {
		return SandboxRoute{}, ErrSandboxRouteUnavailable
	}
	access, err := m.resolveRunnerObservation(ctx, handle, status.RunnerAccess, status.Endpoint)
	if err != nil {
		return SandboxRoute{}, ErrSandboxRouteUnavailable
	}
	parsed, err := url.Parse(strings.TrimSpace(access.WebEndpoint))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return SandboxRoute{}, fmt.Errorf("%w: invalid Runner web endpoint", ErrSandboxRouteUnavailable)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/"
	return SandboxRoute{Upstream: parsed.String(), UpstreamBearer: m.sandboxGatewayToken(record.SandboxID), RuntimeGeneration: runtimeGeneration}, nil
}

// ResolveRunnerControlRoute resolves the Gateway's opaque Sandbox route ID to
// a live provider observation. The returned address is never persisted as
// routing authority and is not dialed by the Control Plane.
func (m *Manager) ResolveRunnerControlRoute(ctx context.Context, routeID string) (SandboxRoute, error) {
	var record persistedRecord
	found := false
	m.mu.RLock()
	for _, candidate := range m.records {
		// Restore preflight needs internal control access before publishing the new Runtime to browsers.
		if restore := candidate.Restore; restore != nil && restore.State == RestorePreparing && candidate.SandboxDeleted &&
			restore.NewSandbox.TaskID == routeID && restore.NewSandbox.TaskID != candidate.SandboxID && restore.TargetRuntimeGeneration == max(candidate.RuntimeGeneration+1, 2) {
			candidate.SandboxID = restore.NewSandbox.TaskID
			candidate.Sandbox = restore.NewSandbox
			candidate.RuntimeGeneration = restore.TargetRuntimeGeneration
			candidate.SandboxDeleted = false
		}
		if candidate.SandboxID == routeID {
			record, found = candidate, true
			break
		}
	}
	m.mu.RUnlock()
	if !found || record.Lost || record.SandboxDeleted || record.Sandbox.ID == "" || record.RuntimeGeneration < 1 {
		return SandboxRoute{}, ErrSandboxRouteUnavailable
	}
	status, err := m.provider.Get(ctx, record.Sandbox)
	if err != nil || !status.Ready {
		return SandboxRoute{}, ErrSandboxRouteUnavailable
	}
	access, err := m.resolveRunnerObservation(ctx, record.Sandbox, status.RunnerAccess, status.Endpoint)
	if err != nil {
		return SandboxRoute{}, ErrSandboxRouteUnavailable
	}
	parsed, err := url.Parse(strings.TrimSpace(access.Endpoint))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "" && parsed.Path != "/" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return SandboxRoute{}, fmt.Errorf("%w: invalid Runner endpoint", ErrSandboxRouteUnavailable)
	}
	upstreamRouteID := ""
	if access.Mode == sandbox.RunnerAccessRelay {
		upstreamRouteID = access.RouteID
	}
	return SandboxRoute{Upstream: strings.TrimRight(parsed.String(), "/"), UpstreamBearer: m.runnerToken(record.SandboxID), UpstreamRouteID: upstreamRouteID, RuntimeGeneration: uint64(record.RuntimeGeneration)}, nil
}
