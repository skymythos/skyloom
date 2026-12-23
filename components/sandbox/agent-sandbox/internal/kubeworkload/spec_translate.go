package kubeworkload

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// TranslateTopology builds only non-secret Pod topology. Lease bindings are
// part of the immutable spec so an idempotent retry can rebuild references
// without replaying or re-exchanging secret material.
func TranslateTopology(spec sandbox.SandboxSpec) (Task, error) {
	if err := spec.Validate(); err != nil {
		return Task{}, err
	}
	if err := validateSourceEnvironment(spec); err != nil {
		return Task{}, err
	}
	if len(spec.Bootstrap.Files) != 0 {
		return Task{}, errors.New("built-in Kubernetes Sandbox does not support verified files; use capability materialization")
	}
	if spec.Bootstrap.Network.EgressPolicy != sandbox.EgressAllowList && spec.Bootstrap.Network.EgressPolicy != sandbox.EgressAllowAll {
		return Task{}, errors.New("built-in Kubernetes Sandbox requires allow-list or allow-all egress")
	}
	var runtimeArgs []string
	if spec.Bootstrap.Runtime.Args != nil {
		runtimeArgs = make([]string, len(spec.Bootstrap.Runtime.Args))
		copy(runtimeArgs, spec.Bootstrap.Runtime.Args)
	}
	task := Task{
		ID: spec.SandboxID, Purpose: spec.Purpose, Image: spec.Bootstrap.Runtime.Image,
		RuntimeCommand: append([]string(nil), spec.Bootstrap.Runtime.Command...),
		RuntimeArgs:    runtimeArgs,
		Readiness:      spec.Bootstrap.Readiness,
		Network:        spec.Bootstrap.Network,
		Labels:         identityLabels(spec),
		Annotations:    map[string]string{"fusion.io/runtime-image": spec.Bootstrap.Runtime.Image},
		RepositoryURL:  spec.Bootstrap.Repository.URL, BaseBranch: spec.Bootstrap.Repository.BaseBranch, BaseRevision: spec.Bootstrap.Repository.BaseRevision,
		GitProxyTaskID: spec.TaskID, Env: append([]sandbox.EnvVar(nil), spec.Bootstrap.Runtime.Env...),
		CapabilityLock: spec.Bootstrap.Capabilities, Resources: cloneResources(spec.Resources),
		PreferredNodeName:    strings.TrimSpace(spec.PreferredNodeName),
		InitializeRepository: spec.Purpose == "" || spec.Purpose == sandbox.PurposeTask,
		AccessPorts:          append([]sandbox.AccessPort(nil), spec.Bootstrap.AccessPorts...),
		SecretData:           make(map[string]string), MCPSecretEnv: make(map[string][]SecretEnvVar),
	}
	if spec.PersistentWorkspace != nil {
		copy := *spec.PersistentWorkspace
		task.PersistentWorkspace = &copy
	}
	for _, env := range task.Env {
		if env.Name == "FUSION_TASK_EGRESS_PROXY_ADDRESS" {
			task.GitProxyAddress = env.Value
		}
	}
	for _, reference := range specLeaseReferences(spec) {
		if len(reference.Bindings) == 0 {
			return Task{}, fmt.Errorf("secret lease %q requires non-secret bindings", reference.LeaseID)
		}
		bindings := make([]SecretEnvVar, 0, len(reference.Bindings))
		for _, name := range reference.Bindings {
			bindings = append(bindings, SecretEnvVar{Name: name, SecretKey: name})
		}
		switch {
		case reference.Audience == "runner:"+spec.SandboxID || strings.HasPrefix(reference.Audience, "runner:"+spec.SandboxID+":"):
			task.SecretEnv = append(task.SecretEnv, bindings...)
		case reference.Audience == "git:"+spec.SandboxID:
			task.InitSecretEnv = append(task.InitSecretEnv, bindings...)
		case reference.Audience == "materializer:"+spec.SandboxID:
			task.CapabilityMaterializerImage = spec.Bootstrap.CapabilityMaterializerImage
			task.CapabilityMaterializerSecretEnv = append(task.CapabilityMaterializerSecretEnv, bindings...)
		case strings.HasPrefix(reference.Audience, "mcp:") && strings.TrimPrefix(reference.Audience, "mcp:") != "":
			capabilityID := strings.TrimPrefix(reference.Audience, "mcp:")
			task.MCPSecretEnv[capabilityID] = append(task.MCPSecretEnv[capabilityID], bindings...)
		default:
			return Task{}, fmt.Errorf("unsupported secret lease audience %q", reference.Audience)
		}
	}
	if len(task.CapabilityLock.Skills) > 0 && task.CapabilityMaterializerImage == "" {
		return Task{}, errors.New("Skill capabilities require a materializer lease")
	}
	return task, nil
}

// PrepareSpecSecrets 预留凭据并填入私有工作负载；调用方在资源写入后提交，失败时撤销。
func PrepareSpecSecrets(ctx context.Context, spec sandbox.SandboxSpec, broker sandbox.SecretLeaseBroker, task *Task) (sandbox.SecretLeasePreparation, error) {
	references := specLeaseReferences(spec)
	if len(references) == 0 {
		return sandbox.SecretLeasePreparation{}, nil
	}
	if broker == nil {
		return sandbox.SecretLeasePreparation{}, errors.New("built-in Sandbox secret lease broker is required")
	}
	preparation, err := broker.PrepareBatch(ctx, references)
	if err != nil {
		return sandbox.SecretLeasePreparation{}, fmt.Errorf("prepare Sandbox secret leases atomically: %w", err)
	}
	materials := preparation.Materials
	for index, reference := range references {
		material := materials[index]
		if len(material) != len(reference.Bindings) {
			AbortLeaseBatch(ctx, broker, preparation.ID)
			return sandbox.SecretLeasePreparation{}, fmt.Errorf("secret lease %q material does not match declared bindings", reference.LeaseID)
		}
		for _, name := range reference.Bindings {
			value, exists := material[name]
			if !exists {
				AbortLeaseBatch(ctx, broker, preparation.ID)
				return sandbox.SecretLeasePreparation{}, fmt.Errorf("secret lease %q is missing binding %q", reference.LeaseID, name)
			}
			task.SecretData[name] = string(value)
			clear(value)
		}
	}
	return preparation, nil
}

// AbortLeaseBatch 以带超时的分离上下文中止未提交的凭据租约批次。
func AbortLeaseBatch(ctx context.Context, broker sandbox.SecretLeaseBroker, batchID string) {
	if broker == nil || batchID == "" {
		return
	}
	abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := broker.AbortBatch(abortCtx, batchID); err != nil {
		slog.Warn("abort secret lease batch failed", "batchId", batchID, "error", err)
	}
}

// MarkPersistedSecretBindings reconstructs Secret references for an idempotent
// retry after the one-time lease material has already been persisted.
func MarkPersistedSecretBindings(spec sandbox.SandboxSpec, task *Task) {
	for _, reference := range specLeaseReferences(spec) {
		for _, binding := range reference.Bindings {
			task.SecretData[binding] = "<persisted>"
		}
	}
}

func specLeaseReferences(spec sandbox.SandboxSpec) []sandbox.SecretLeaseRef {
	references := append([]sandbox.SecretLeaseRef(nil), spec.Bootstrap.SecretLeases...)
	if lease := spec.Bootstrap.Repository.GitLease; lease != nil {
		references = append(references, *lease)
	}
	unique := make([]sandbox.SecretLeaseRef, 0, len(references))
	seen := make(map[string]struct{}, len(references))
	for _, reference := range references {
		if _, exists := seen[reference.LeaseID]; exists {
			continue
		}
		seen[reference.LeaseID] = struct{}{}
		unique = append(unique, reference)
	}
	return unique
}

func cloneResources(resources sandbox.ResourceRequirements) sandbox.ResourceRequirements {
	clone := sandbox.ResourceRequirements{Requests: make(map[string]string, len(resources.Requests)), Limits: make(map[string]string, len(resources.Limits))}
	for key, value := range resources.Requests {
		clone.Requests[key] = value
	}
	for key, value := range resources.Limits {
		clone.Limits[key] = value
	}
	return clone
}
