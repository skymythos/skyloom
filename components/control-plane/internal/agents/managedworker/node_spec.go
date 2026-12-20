package managedworker

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed/automationstep"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func bindPublishedStep(node *managed.NodeSpec, n automation.Node, req automation.ExecuteRequest, memory []automation.FlowMemoryEntry) error {
	ref := n.ManagedAgentRef
	if !validPublishedBinding(n, node.Model) {
		return errors.New("incomplete or inconsistent published agent execution")
	}
	exec, err := automation.ExecutionNode(req.Revision.Definition, n)
	if err != nil {
		return err
	}
	timeout, retries, err := publishedLimits(n)
	if err != nil {
		return err
	}
	params := publishedParameters(exec.Inputs, req.Inputs)
	node.Prompt = exec.Prompt
	node.Automation = &managed.AutomationStep{
		AgentID: ref.AgentID, Version: ref.Version, ExecutionDigest: n.ExecutionDigest,
		Inputs: exec.Inputs, Outputs: exec.Outputs, Parameters: params, UserMessage: req.UserMessage,
		Timeout: timeout, Retries: retries, Memory: slices.Clone(memory),
	}
	return nil
}

func validPublishedBinding(n automation.Node, model managed.ModelSpec) bool {
	return n.ManagedAgentRef != nil && n.ManagedAgentRef.Valid() && n.ExecutionDigest != "" && model.ModelID != "" && n.RuntimeID != "" && n.ManagedProtocol != "" && n.ManagedProtocol == model.Protocol
}

func publishedLimits(n automation.Node) (time.Duration, int, error) {
	timeout, err := time.ParseDuration(n.Timeout)
	if err != nil || timeout <= 0 || timeout > time.Hour {
		return 0, 0, errors.New("invalid timeout")
	}
	retries, err := strconv.Atoi(n.Retries)
	if err != nil || retries < 0 || retries > 3 {
		return 0, 0, errors.New("invalid retries")
	}
	return timeout, retries, nil
}

func publishedParameters(inputs []automation.Field, runInputs automation.Values) automation.Values {
	params := automation.Values{}
	for _, input := range inputs {
		key := input.Name
		if input.Source != "" {
			var ok bool
			if key, ok = strings.CutPrefix(input.Source, "task:"); !ok {
				continue
			}
		}
		if v, ok := runInputs[key]; ok {
			params[key] = v
		}
	}
	return params
}

func convertWorkNode(
	n automation.Node,
	userMsg string,
	deps []string,
	models map[string]automation.ModelCredential,
	mat automation.NodeMaterialization,
	downloads *automation.CapabilityDownloads,
) managed.NodeSpec {
	prompt := strings.TrimSpace(n.Prompt)
	if userMsg != "" {
		prompt = strings.TrimSpace(prompt + "\n" + userMsg)
	}
	if memPrompt, err := automationstep.FlowMemoryPrompt(mat.Memory); err == nil && memPrompt != "" {
		prompt += memPrompt
	}
	cred := resolveCredentialForNode(n, models)
	runtimeID := resolveRuntimeID(n, cred.Protocol)
	return managed.NodeSpec{
		ID:           n.ID,
		DependsOn:    slices.Clone(deps),
		Name:         n.Name,
		Prompt:       prompt,
		WorkDir:      automationWorkDir,
		RuntimeID:    runtimeID,
		Env:          cloneMaterializedValues(mat.Values),
		VaultSecrets: convertVaultSecrets(mat.VaultSecrets),
		Materialize:  buildWorkerNodeMaterialization(mat, downloads),
		Model: managed.ModelSpec{
			RuntimeID:           runtimeID,
			ModelID:             cred.ModelID,
			BaseURL:             cred.BaseURL,
			Protocol:            cred.Protocol,
			APIKeyEnv:           defaultModelAPIKeyEnv,
			APIKey:              string(cred.Secret),
			RuntimeCapabilities: cred.ToRuntime(),
			Instructions:        n.RolePrompt,
		},
	}
}
