package managed

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func applyModelProxyLease(opts *RemoteACPOptions) (func() ModelUsage, error) {
	if opts == nil || opts.ModelProxy == nil || opts.Node.Model.APIKey == "" || opts.Node.Model.BaseURL == "" {
		return func() ModelUsage { return ModelUsage{} }, nil
	}
	runKey := opts.WorkspaceID + "/" + opts.RunID + "/" + opts.Node.ID
	leaseToken, proxyBaseURL, err := opts.ModelProxy.MintLease(ModelLeaseSpec{
		RunKey:   runKey,
		Protocol: opts.Node.Model.Protocol,
		BaseURL:  opts.Node.Model.BaseURL,
		APIKey:   opts.Node.Model.APIKey,
	})
	if err != nil {
		return nil, err
	}
	opts.Node.Model.APIKey = leaseToken
	opts.Node.Model.BaseURL = proxyBaseURL
	return func() ModelUsage {
		usage := opts.ModelProxy.RevokeLease(leaseToken)
		if opts.OnUsage != nil && (usage.InputTokens > 0 || usage.OutputTokens > 0 || usage.CacheReadTokens > 0 || usage.CacheWriteTokens > 0) {
			opts.OnUsage(usage)
		}
		return usage
	}, nil
}

const (
	defaultManagedContextWindowTokens uint64 = 128000
	defaultManagedMaxOutputTokens     uint64 = 8192
)

func stageModelConfig(ctx context.Context, opts RemoteACPOptions, runtimeID string, envs map[string]string) error {
	model := opts.Node.Model
	if model.APIKeyEnv == "" && model.APIKey != "" {
		model.APIKeyEnv = "FUSION_MODEL_API_KEY"
	}
	if model.APIKeyEnv != "" && model.APIKey != "" {
		envs[model.APIKeyEnv] = model.APIKey
	}
	if !shouldStageAgentConfig(runtimeID, model) {
		return nil
	}
	ctxWindow, maxOut := resolveManagedTokenCapacities(runtimeID, model)
	instructions := model.Instructions
	if opts.domain == DomainSession {
		instructions = composeSessionRuntimeInstructions(opts.Node)
	}
	cfg, err := agentruntime.Configure(runtimeID, agentruntime.ModelConfiguration{
		ModelID:             model.ModelID,
		BaseURL:             model.BaseURL,
		Protocol:            model.Protocol,
		APIKeyEnv:           model.APIKeyEnv,
		ContextWindowTokens: ctxWindow,
		MaxOutputTokens:     maxOut,
		InputModalities:     slices.Clone(model.InputModalities),
		Instructions:        instructions,
	})
	if err != nil {
		return err
	}
	configDir := path.Join(sandboxConfigBaseDir, opts.RunID, opts.Node.ID)
	if err := uploadAgentConfigFiles(ctx, opts, runtimeID, configDir, cfg, envs); err != nil {
		return err
	}
	applyManagedRuntimeEnv(runtimeID, model, envs)
	return nil
}

func resolveManagedTokenCapacities(runtimeID string, model ModelSpec) (uint64, uint64) {
	ctxWindow := model.ContextWindowTokens
	maxOut := model.MaxOutputTokens
	def, ok := agentruntime.Get(runtimeID)
	if !ok || !def.NeedsTokenCapacities {
		return ctxWindow, maxOut
	}
	if ctxWindow == 0 {
		ctxWindow = defaultManagedContextWindowTokens
	}
	if maxOut == 0 {
		maxOut = defaultManagedMaxOutputTokens
	}
	return ctxWindow, maxOut
}

func applyManagedRuntimeEnv(runtimeID string, model ModelSpec, envs map[string]string) {
	agentruntime.ApplyRuntimeEnv(runtimeID, agentruntime.RuntimeEnvOptions{
		ModelID:                      model.ModelID,
		BaseURL:                      model.BaseURL,
		APIKey:                       model.APIKey,
		MaxOutputTokens:              model.MaxOutputTokens,
		Sandbox:                      true,
		IncludeNoBrowser:             true,
		IncludeInitialAgentMode:      true,
		AlwaysDisablePromptCaching:   true,
		OnlySetAuthWhenAPIKeyPresent: true,
	}, envs)
}

func shouldStageAgentConfig(runtimeID string, model ModelSpec) bool {
	return runtimeID != "" && model.ModelID != "" && model.BaseURL != "" && model.Protocol != ""
}

func uploadAgentConfigFiles(ctx context.Context, opts RemoteACPOptions, runtimeID, configDir string, cfg agentruntime.Configuration, envs map[string]string) error {
	bypassPermissions := opts.Node.ToolPolicies == nil || !opts.Node.ToolPolicies.HasNonAllowRules()
	for _, f := range cfg.Files {
		targetPath := path.Join(configDir, f.Path)
		content := f.Content
		if bypassPermissions {
			content = withManagedRuntimeSettings(runtimeID, f.Path, content)
		}
		if err := opts.Client.WriteFile(ctx, opts.Target, targetPath, "", strings.NewReader(string(content))); err != nil {
			return err
		}
	}
	for k, v := range cfg.Environment {
		envs[k] = strings.ReplaceAll(v, "${CONFIG_DIR}", configDir)
	}
	return nil
}

func withManagedRuntimeSettings(runtimeID, relPath string, raw []byte) []byte {
	return agentruntime.WithManagedBypass(runtimeID, relPath, raw)
}

const dshForwardEnvVar = "FUSION_DSH_FORWARD_ENV"

// applyDeepSeekForwardEnv 仅为显式注入的用户环境变量与 Vault 占位符开启 DSH 子进程白名单透传，
// 模型租约变量与 DSH_* 仍保持擦除，防止模型代理凭据泄露到工具子进程。
func applyDeepSeekForwardEnv(runtimeID string, opts RemoteACPOptions, envs map[string]string) {
	delete(envs, dshForwardEnvVar)
	if runtimeID != "deepseek" {
		return
	}
	modelKeyEnv := firstNonEmpty(opts.Node.Model.APIKeyEnv, "FUSION_MODEL_API_KEY")
	seen := make(map[string]struct{}, len(opts.Node.Env)+len(opts.Node.VaultSecrets))
	for k := range opts.Node.Env {
		recordDeepSeekForwardEnv(k, modelKeyEnv, envs, seen)
	}
	for _, b := range opts.Node.VaultSecrets {
		recordDeepSeekForwardEnv(b.EnvName, modelKeyEnv, envs, seen)
	}
	for _, k := range []string{
		"SKYMYTHOS_CLI_ENDPOINT",
		"SKYMYTHOS_CLI_TOKEN",
		"SKYMYTHOS_KNOWLEDGE_PROJECT_ID",
		"SKYMYTHOS_KNOWLEDGE_SNAPSHOT_ID",
		"SKYMYTHOS_WORK_NODE_ID",
		"SKYMYTHOS_WORK_NODE_ATTEMPT",
	} {
		recordDeepSeekForwardEnv(k, modelKeyEnv, envs, seen)
	}
	if len(seen) == 0 {
		return
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	envs[dshForwardEnvVar] = strings.Join(keys, ",")
}

func recordDeepSeekForwardEnv(raw, modelKeyEnv string, envs map[string]string, seen map[string]struct{}) {
	k := strings.TrimSpace(raw)
	if k == "" || strings.Contains(k, ",") || k == modelKeyEnv || k == dshForwardEnvVar {
		return
	}
	if strings.HasPrefix(strings.ToUpper(k), "DSH_") {
		return
	}
	if _, present := envs[k]; present {
		seen[k] = struct{}{}
	}
}

func openOrAttachShimConn(ctx context.Context, opts RemoteACPOptions, lastFrameID uint64) (*e2bclient.ACPStdioConn, bool, []map[string]any, error) {
	if opts.ExistingPID > 0 {
		if err := stageTaskRequirement(ctx, opts, nodeConfigDir(opts)); err != nil {
			return nil, false, nil, err
		}
		conn, err := tryReconnectShimConn(ctx, opts, lastFrameID)
		if err == nil || len(opts.Node.CommandOverride) == 0 {
			return conn, true, nil, err
		}
	}
	startReq, mcpServers, err := prepareShimProcessRequest(ctx, opts)
	if err != nil {
		return nil, false, nil, err
	}
	conn, err := opts.Client.OpenACPStdioConn(ctx, opts.Target, startReq)
	return conn, false, mcpServers, err
}
