package remotetask

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// resolveExecutionCapabilities 冻结本次实际执行目标，而不是让 Planner 推断本机 CLI 或云端模型能力。
func (m *Manager) resolveExecutionCapabilities(ctx context.Context, request CreateRequest, model llmgateway.ResolvedModel, selectedRuntime RuntimeSelection, taskID string) (*executionmanifest.ExecutionCapabilitySnapshot, error) {

	if err := rejectRetiredLocalExecution(request); err != nil {
		return nil, err
	}
	if model.Model == "" || model.ModelID == "" || model.GatewayID == "" || model.GatewayRevision == 0 || model.CredentialRevision == 0 || model.SupportedProtocols == nil && !model.Protocol.Valid() || selectedRuntime.RunnerImage == "" || selectedRuntime.Revision == 0 {
		return nil, errors.New("resolved cloud execution model or runtime is incomplete")
	}
	defaultRuntime, supported, exists := modelExecutionRuntimes(model)
	if !exists {
		return nil, fmt.Errorf("model protocol %q has no Agent Runtime", model.Protocol)
	}
	snapshot := &executionmanifest.ExecutionCapabilitySnapshot{
		TargetKind: executionmanifest.ExecutionTargetSandbox, TargetID: selectedRuntime.RunnerImage,
		ObservedAt: time.Now().UTC(), ManifestVersion: executionmanifest.APIVersion,
		Platform: "linux/" + runtime.GOARCH, Evidence: "declared",
		Profile: executionmanifest.ExecutionProfileCapabilities{
			ID: model.Model, Revision: CloudExecutionProfileRevision(model, selectedRuntime), RuntimeID: defaultRuntime.RuntimeID,
			SupportedRuntimeIDs: supported, ModelID: model.ModelID, ModelSource: executionmanifest.ModelSourcePlatform, Unattended: true,
		},
		Features: executionmanifest.ExecutionFeatures{Skills: executionmanifest.CapabilitySupported, MCP: executionmanifest.CapabilitySupported, Subagents: executionmanifest.CapabilitySupported, SystemEnvironment: executionmanifest.CapabilitySupported},
	}
	snapshot.Seal()
	if err := snapshot.ValidateForPlanning(time.Now().UTC()); err != nil {
		return nil, err
	}
	return snapshot, nil
}

func CloudExecutionProfileRevision(model llmgateway.ResolvedModel, selectedRuntime RuntimeSelection) string {
	identity := fmt.Sprintf("%q/%d/%d/%q/%q/%q/%q/%d/%q", model.GatewayID, model.GatewayRevision, model.CredentialRevision, model.Model, model.ProviderID, model.ModelID, model.Protocol, selectedRuntime.Revision, selectedRuntime.RunnerImage)
	if model.SupportedProtocols != nil {
		protocols, _ := json.Marshal(normalizedModelProtocols(model.SupportedProtocols))
		identity = fmt.Sprintf("%q/%d/%d/%q/%q/%q/%s/%d/%q", model.GatewayID, model.GatewayRevision, model.CredentialRevision, model.Model, model.ProviderID, model.ModelID, protocols, selectedRuntime.Revision, selectedRuntime.RunnerImage)
	}
	digest := sha256.Sum256([]byte(identity))
	return "sha256:" + hex.EncodeToString(digest[:])
}

func validatePlanningCapabilities(expected, planned *executionmanifest.ExecutionCapabilitySnapshot) error {
	if expected == nil || planned == nil || expected.Revision != planned.Revision {
		return errors.New("Planner changed or omitted frozen execution capabilities")
	}
	if err := expected.Validate(); err != nil {
		return err
	}
	return planned.Validate()
}

// modelExecutionRuntimes 的新快照表达所有可选 CLI，Pi 优先；Pi 与 DSH 要求显式模型容量。
// nil 能力集合保留旧协议对应的默认 Runtime，保持历史快照摘要不变。
func modelExecutionRuntimes(model llmgateway.ResolvedModel) (agentruntime.Descriptor, []string, bool) {
	available := availableModelRuntimes(model)
	if len(available) == 0 {
		return agentruntime.Descriptor{}, nil, false
	}
	primary := agentruntime.PreferredTaskRuntime(available, model.SupportedProtocols != nil)

	descriptor, _ := agentruntime.Lookup(primary)
	supported := make([]string, 0, len(available)-1)
	for _, id := range available {
		if id != primary {
			supported = append(supported, id)
		}
	}
	return descriptor, supported, true
}

func availableModelRuntimes(model llmgateway.ResolvedModel) []string {
	var available []string
	for _, descriptor := range agentruntime.Catalog() {
		if !agentruntime.ModelCandidate(descriptor.RuntimeID, modelTokenCapacityAvailable(model), model.SupportedProtocols != nil) {
			continue
		}
		if model.SupportedProtocols == nil {
			if agentruntime.Supports(descriptor.RuntimeID, model.Protocol) {
				available = append(available, descriptor.RuntimeID)
			}
			continue
		}
		if _, ok := selectTaskCLIProtocol(model, descriptor.RuntimeID); ok {
			available = append(available, descriptor.RuntimeID)
		}
	}
	return available
}
