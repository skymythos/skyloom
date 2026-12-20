package managedrunner

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func parseTaskManifest(req runnerport.StartExecutionRequest, cfg ClientConfig) (managed.RunSpec, *managed.GitSpec, error) {
	raw := bytes.TrimSpace(req.Spec.ManifestYAML)
	if len(raw) > 0 && (!json.Valid(raw) || bytes.Contains(raw, []byte(executionmanifest.APIVersion))) {
		manifest, err := executionmanifest.DecodeStrict(req.Spec.ManifestYAML, req.Spec.ManifestSHA256)
		if err != nil {
			return managed.RunSpec{}, nil, fmt.Errorf("%w: %w", runnerport.ErrInvalidRequest, err)
		}
		return buildRunSpecFromManifest(manifest, req, cfg), buildGitSpecFromManifest(manifest, req, cfg), nil
	}
	return parseLegacyJSONManifest(req, cfg)
}

func buildRunSpecFromManifest(manifest executionmanifest.Manifest, req runnerport.StartExecutionRequest, cfg ClientConfig) managed.RunSpec {
	gitPtr := buildGitSpecFromManifest(manifest, req, cfg)
	recovery := manifest.Spec.Flow.Policy.Recovery
	nodes := make([]managed.NodeSpec, 0, len(manifest.Spec.Flow.WorkNodes))
	for _, stage := range manifest.Spec.Flow.WorkNodes {
		nodes = append(nodes, mapManifestStageToNode(stage, manifest, recovery.MaxGateRepairsPerAttempt, cfg, req.ModelAPIKey))
	}
	return managed.RunSpec{
		WorkspaceID: firstNonEmptyString(manifest.Metadata.WorkspaceID, "default"),
		RunID:       firstNonEmptyString(manifest.Metadata.TaskID, req.IdempotencyKey, "task-e2b"),
		Domain:      managed.DomainTask,
		ActorUserID: strings.TrimSpace(manifest.Metadata.CreatedByUserID),
		ClusterID:   cfg.ClusterID,
		Parallelism: len(nodes),
		Rework: managed.ReworkPolicy{
			MaxReworksPerTarget: recovery.MaxReworksPerTarget,
			MaxTotalReworks:     recovery.MaxTotalReworks,
		},
		Nodes: nodes,
		Git:   gitPtr,
	}
}

func mapManifestStageToNode(
	stage executionmanifest.Stage,
	manifest executionmanifest.Manifest,
	maxRepairs int,
	cfg ClientConfig,
	taskModelAPIKey string,
) managed.NodeSpec {
	runtimeID := firstNonEmptyString(stage.Agent.Runtime.Name, cfg.DefaultRuntimeID, agentruntime.DefaultTaskRuntimeID)
	apiKey := manifestModelAPIKey(stage.Agent.Model.Gateway.APIKeyFromSystemEnv, taskModelAPIKey, cfg.ResolveModelKey)
	var gateCmd []string
	if stage.UnitGate != nil && strings.TrimSpace(stage.UnitGate.Command) != "" {
		gateShell := firstNonEmptyString(stage.UnitGate.Shell, "sh")
		gateCmd = []string{gateShell, "-c", stage.UnitGate.Command}
	}
	outputPaths := make([]string, 0, len(stage.Outputs))
	var gateOutputs []managed.GateOutputSpec
	for _, out := range stage.Outputs {
		if p := strings.TrimSpace(out.Path); p != "" {
			outputPaths = append(outputPaths, p)
		}
		if gk := strings.TrimSpace(out.GateKind); gk != "" {
			gateOutputs = append(gateOutputs, managed.GateOutputSpec{
				Name:     out.Name,
				Path:     out.Path,
				GateKind: gk,
				Required: out.Required,
			})
		}
	}
	return managed.NodeSpec{
		ID:              stage.ID,
		DependsOn:       append([]string(nil), stage.DependsOn...),
		Name:            stage.DisplayName,
		Prompt:          stage.Prompt,
		WorkDir:         firstNonEmptyString(stage.Workspace, manifest.Spec.Task.Workspace, cfg.DefaultWorkDir, "/workspace/repo"),
		RuntimeID:       runtimeID,
		CommandOverride: cfg.CommandOverride,
		Env:             resolveStageEnv(stage.Environment, cfg.ResolveModelKey),
		Model: managed.ModelSpec{
			RuntimeID:           runtimeID,
			ModelID:             stage.Agent.Model.Name,
			BaseURL:             stage.Agent.Model.Gateway.Address,
			Protocol:            stage.Agent.Model.Protocol,
			APIKeyEnv:           stage.Agent.Model.Gateway.APIKeyFromSystemEnv,
			APIKey:              apiKey,
			RuntimeCapabilities: stage.Agent.Model.Clone(),
		},
		GateCommand:    gateCmd,
		MaxGateRepairs: maxRepairs,
		AwaitApproval:  stage.CompletionApproval != nil || stage.Interaction.Approval.Enabled,
		OutputPaths:    outputPaths,
		GateOutputs:    gateOutputs,
		Materialize:    buildStageMaterialization(stage.MCPServers, cfg.ResolveModelKey),
	}
}

func manifestModelAPIKey(envKey, taskModelAPIKey string, lookup func(string) string) string {
	envKey = strings.TrimSpace(envKey)
	if envKey == runnerv1.RunnerModelAPIKeyEnv {
		return taskModelAPIKey
	}
	if envKey != "" && lookup != nil {
		return lookup(envKey)
	}
	return ""
}

func resolveStageEnv(vars []executionmanifest.EnvironmentVariable, lookup func(string) string) map[string]string {
	if len(vars) == 0 {
		return nil
	}
	out := make(map[string]string, len(vars))
	for _, v := range vars {
		name := strings.TrimSpace(v.Name)
		if name == "" {
			continue
		}
		val := v.Value
		if val == "" && strings.TrimSpace(v.ValueFromSystemEnv) != "" && lookup != nil {
			val = lookup(strings.TrimSpace(v.ValueFromSystemEnv))
		}
		out[name] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func buildStageMaterialization(servers []executionmanifest.MCPServer, lookup func(string) string) *managed.NodeMaterializationSpec {
	if len(servers) == 0 {
		return nil
	}
	out := make([]managed.MCPServerSpec, 0, len(servers))
	for _, srv := range servers {
		hdrs := resolveMCPHeaders(srv.Headers, lookup)
		if srv.Authentication.TokenFromSystemEnv != "" && lookup != nil {
			if tok := lookup(strings.TrimSpace(srv.Authentication.TokenFromSystemEnv)); tok != "" && hdrs["Authorization"] == "" {
				hdrs["Authorization"] = "Bearer " + tok
			}
		}
		out = append(out, managed.MCPServerSpec{
			Name:    srv.Name,
			Type:    srv.Transport,
			URL:     srv.Address,
			Command: srv.Command,
			Args:    append([]string(nil), srv.Args...),
			Headers: hdrs,
		})
	}
	return &managed.NodeMaterializationSpec{MCPServers: out}
}

func resolveMCPHeaders(headers map[string]executionmanifest.Header, lookup func(string) string) map[string]string {
	out := make(map[string]string, len(headers))
	for k, h := range headers {
		val := h.Value
		if val == "" && strings.TrimSpace(h.ValueFromSystemEnv) != "" && lookup != nil {
			val = lookup(strings.TrimSpace(h.ValueFromSystemEnv))
		}
		if val != "" {
			out[k] = val
		}
	}
	return out
}

func buildGitSpecFromManifest(manifest executionmanifest.Manifest, req runnerport.StartExecutionRequest, cfg ClientConfig) *managed.GitSpec {
	repo := manifest.Spec.Task.Repository
	if strings.TrimSpace(repo.CloneURL) == "" {
		return nil
	}
	provider := firstNonEmptyString(req.Publish.Provider, repo.Provider)
	return &managed.GitSpec{
		Provider:      provider,
		BaseURL:       req.Publish.BaseURL,
		APIBaseURL:    req.Publish.APIBaseURL,
		AuthHeader:    gitHTTPAuthorization(req.Publish.GitToken, provider),
		RepositoryURL: repo.CloneURL,
		BaseBranch:    repo.BaseBranch,
		TargetBranch:  repo.DeliveryBranch,
		WorkspacePath: firstNonEmptyString(repo.CloneBasePath, manifest.Spec.Task.Workspace, cfg.DefaultWorkDir, "/workspace/repo"),
	}
}

// gitHTTPAuthorization 将个人令牌转换为 Git smart HTTP 的认证头。
func gitHTTPAuthorization(token, provider string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	var username string
	switch provider {
	case "github":
		username = "x-access-token"
	case "gitlab":
		username = "oauth2"
	default:
		// 旧 JSON 请求可以不指定提供方，沿用其原有的 bearer 合同。
		return "Bearer " + token
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+token))
}

func parseLegacyJSONManifest(req runnerport.StartExecutionRequest, cfg ClientConfig) (managed.RunSpec, *managed.GitSpec, error) {
	var parsed struct {
		WorkspaceID     string `json:"workspaceId"`
		TaskID          string `json:"taskId"`
		CreatedByUserID string `json:"createdByUserId"`
		Prompt          string `json:"prompt"`
		RuntimeID       string `json:"runtimeId"`
		Repository      struct {
			URL        string `json:"url"`
			BaseBranch string `json:"baseBranch"`
			BaseRev    string `json:"baseRevision"`
		} `json:"repository"`
	}
	if len(req.Spec.ManifestYAML) > 0 && json.Valid(req.Spec.ManifestYAML) {
		_ = json.Unmarshal(req.Spec.ManifestYAML, &parsed)
	}
	wsID := firstNonEmptyString(parsed.WorkspaceID, "default")
	taskID := firstNonEmptyString(parsed.TaskID, req.IdempotencyKey, "task-e2b")
	runtimeID := firstNonEmptyString(parsed.RuntimeID, cfg.DefaultRuntimeID, agentruntime.DefaultTaskRuntimeID)
	var gitPtr *managed.GitSpec
	if strings.TrimSpace(parsed.Repository.URL) != "" {
		g := managed.GitSpec{
			Provider:      req.Publish.Provider,
			BaseURL:       req.Publish.BaseURL,
			APIBaseURL:    req.Publish.APIBaseURL,
			AuthHeader:    gitHTTPAuthorization(req.Publish.GitToken, req.Publish.Provider),
			RepositoryURL: parsed.Repository.URL,
			BaseBranch:    parsed.Repository.BaseBranch,
			BaseRevision:  parsed.Repository.BaseRev,
			WorkspacePath: firstNonEmptyString(cfg.DefaultWorkDir, "/workspace/repo"),
		}
		gitPtr = &g
	}
	return managed.RunSpec{
		WorkspaceID: wsID,
		RunID:       taskID,
		Domain:      managed.DomainTask,
		ActorUserID: strings.TrimSpace(parsed.CreatedByUserID),
		ClusterID:   cfg.ClusterID,
		Nodes: []managed.NodeSpec{{
			ID:              "worknode-1",
			RuntimeID:       runtimeID,
			Prompt:          firstNonEmptyString(parsed.Prompt, "execute task"),
			WorkDir:         firstNonEmptyString(cfg.DefaultWorkDir, "/workspace/repo"),
			CommandOverride: cfg.CommandOverride,
		}},
		Git: gitPtr,
	}, gitPtr, nil
}
