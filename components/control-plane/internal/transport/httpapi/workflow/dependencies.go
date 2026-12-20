package workflow

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// DependencyValidator keeps model compatibility and published dependency
// checks outside the transport. Workflow writes fail closed when it is absent.
type DependencyValidator interface {
	ValidateWorkNodeModelCompatibility(context.Context, stageregistry.Spec) error
	MissingWorkNodeDependencies(context.Context, iam.Principal, string, stageregistry.Spec) []string
	MissingFlowDependencies(context.Context, string, flowregistry.Spec) ([]string, error)
	MissingPublishedWorkNodeDependencies(context.Context, iam.Principal, string, string) ([]string, error)
}

type modelCatalog interface {
	ListAvailable(context.Context) ([]llmgateway.AvailableGateway, error)
}

type dependencyValidator struct {
	capabilities capabilityregistry.Service
	worknodes    stageregistry.Service
	models       modelCatalog
}

func NewDependencyValidator(capabilities capabilityregistry.Service, worknodes stageregistry.Service, models modelCatalog) DependencyValidator {
	return &dependencyValidator{capabilities: capabilities, worknodes: worknodes, models: models}
}

func (validator *dependencyValidator) ValidateWorkNodeModelCompatibility(ctx context.Context, spec stageregistry.Spec) error {
	runtimeName := strings.TrimSpace(spec.AgentRuntime.Name)
	if runtimeName != "" {
		if _, exists := agentruntime.Lookup(runtimeName); !exists {
			return fmt.Errorf("%w: unsupported Agent Runtime", stageregistry.ErrInvalid)
		}
	}
	references := []string{spec.Model}
	for _, subagent := range spec.Subagents {
		references = append(references, subagent.Model)
	}
	requiresCatalog := false
	for _, reference := range references {
		requiresCatalog = requiresCatalog || strings.TrimSpace(reference) != "task-default"
	}
	if !requiresCatalog {
		return nil
	}
	if validator == nil || validator.models == nil {
		return fmt.Errorf("%w: model catalog unavailable", stageregistry.ErrInvalid)
	}
	gateways, err := validator.models.ListAvailable(ctx)
	if err != nil {
		return fmt.Errorf("%w: list model catalog", stageregistry.ErrInvalid)
	}
	protocols := make(map[string]runnerv1.ModelProtocol)
	for _, gateway := range gateways {
		for logicalName, model := range gateway.Models {
			protocols[gateway.ID+"/"+logicalName] = model.Protocol
		}
	}
	for _, reference := range references {
		if reference == "task-default" {
			continue
		}
		protocol, exists := protocols[reference]
		if !exists {
			return fmt.Errorf("%w: model is incompatible with Agent Runtime", stageregistry.ErrInvalid)
		}
		if runtimeName != "" {
			if !agentruntime.Supports(runtimeName, protocol) {
				return fmt.Errorf("%w: model is incompatible with Agent Runtime", stageregistry.ErrInvalid)
			}
			continue
		}
		if _, supported := agentruntime.Default(protocol); !supported {
			return fmt.Errorf("%w: model is incompatible with Agent Runtime", stageregistry.ErrInvalid)
		}
	}
	return nil
}

func (validator *dependencyValidator) MissingWorkNodeDependencies(ctx context.Context, principal iam.Principal, workspaceID string, spec stageregistry.Spec) []string {
	missing := make([]string, 0)
	for _, raw := range spec.Skills {
		name, version, ok := exactReference(raw)
		if !ok {
			missing = append(missing, "Skill "+strings.TrimSpace(raw)+" must use name@version or name@latest")
			continue
		}
		if validator == nil || validator.capabilities == nil {
			missing = append(missing, "Skill "+name+"@"+version)
			continue
		}
		_, err := validator.capabilities.Resolve(ctx, principal, capabilityregistry.ResolveRequest{WorkspaceID: workspaceID, References: []capabilityregistry.CapabilityReference{{Kind: capabilityregistry.KindSkill, Name: name, Version: version, Required: true}}})
		if err != nil {
			missing = append(missing, "Skill "+name+"@"+version)
		}
	}
	return sortedUnique(missing)
}

func (validator *dependencyValidator) MissingFlowDependencies(ctx context.Context, workspaceID string, spec flowregistry.Spec) ([]string, error) {
	if validator == nil || validator.worknodes == nil {
		return nil, fmt.Errorf("worknode registry unavailable")
	}
	definitions, err := validator.worknodes.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	missing := make([]string, 0)
	for _, planned := range spec.WorkNodes {
		if planned.Template == nil {
			continue
		}
		definition, selectErr := stageregistry.SelectDefinition(definitions, workspaceID, planned.Template.Name, planned.Template.WorkspaceID)
		if errors.Is(selectErr, stageregistry.ErrAmbiguous) {
			return nil, selectErr
		}
		authoredVersion := strings.TrimSpace(planned.Template.Version)
		alias := authoredVersion == "" || authoredVersion == "latest"
		version := authoredVersion
		if alias {
			version = definition.Tags["latest"]
		}
		found := false
		for _, release := range definition.Releases {
			if release.Version == version && (alias || release.Digest == planned.Template.Digest) {
				found = true
				break
			}
		}
		if !found {
			displayVersion := authoredVersion
			if alias {
				displayVersion = "latest"
			}
			missing = append(missing, fmt.Sprintf("WorkNode %s@%s", planned.Template.Name, displayVersion))
		}
	}
	return sortedUnique(missing), nil
}

func (validator *dependencyValidator) MissingPublishedWorkNodeDependencies(ctx context.Context, principal iam.Principal, workspaceID, name string) ([]string, error) {
	if validator == nil || validator.worknodes == nil {
		return nil, fmt.Errorf("worknode registry unavailable")
	}
	definitions, err := validator.worknodes.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for _, definition := range definitions {
		if definition.Name != name || definition.Draft == nil {
			continue
		}
		return validator.MissingWorkNodeDependencies(ctx, principal, workspaceID, definition.Draft.Spec), nil
	}
	return nil, stageregistry.ErrNotFound
}

func exactReference(value string) (string, string, bool) {
	value = strings.TrimSpace(value)
	separator := strings.LastIndex(value, "@")
	if separator <= 0 || separator == len(value)-1 {
		return "", "", false
	}
	return value[:separator], value[separator+1:], true
}

func sortedUnique(values []string) []string {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
