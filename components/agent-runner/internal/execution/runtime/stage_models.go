package taskruntime

import (
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// workNodeModels 读取已验证并物化的唯一 Manifest；节点只能改变协议，不能借此换模型、凭据或网关来源。
func workNodeModels(taskDir string, injected model.Resolved) (map[string]model.Resolved, error) {
	if taskDir == "" || injected.Source == executionmanifest.ModelSourceLocalCLI {
		return nil, nil
	}
	root, err := os.OpenRoot(taskDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("agent-execution-manifest.yaml")
	if os.IsNotExist(err) {
		return nil, nil // 旧本地执行没有 Runner V1 Manifest，沿用原单协议配置。
	}
	if err != nil {
		return nil, err
	}
	manifest, err := executionmanifest.DecodeStrict(raw, "")
	if err != nil {
		return nil, err
	}
	models := make(map[string]model.Resolved, len(manifest.Spec.Flow.WorkNodes))
	for _, stage := range manifest.Spec.Flow.WorkNodes {
		resolved, err := bindWorkNodeModel(injected, stage.Agent.Model)
		if err != nil {
			return nil, fmt.Errorf("WorkNode %q model: %w", stage.ID, err)
		}
		models[stage.ID] = resolved
	}
	return models, nil
}

func bindWorkNodeModel(injected model.Resolved, frozen executionmanifest.Model) (model.Resolved, error) {
	if !sameTaskCredential(injected, frozen) || frozen.ContextWindowTokens != injected.ContextWindowTokens || frozen.MaxOutputTokens != injected.MaxOutputTokens || !slices.Equal(frozen.InputModalities, injected.InputModalities) {
		return model.Resolved{}, fmt.Errorf("frozen model does not match injected task credential")
	}
	if !sameModelGatewayOrigin(injected.BaseURL, frozen.Gateway.Address) {
		return model.Resolved{}, fmt.Errorf("frozen model gateway origin changed")
	}
	resolved := injected.Clone()
	resolved.Protocol, resolved.BaseURL = frozen.Protocol, frozen.Gateway.Address
	return resolved, nil
}

func sameTaskCredential(injected model.Resolved, frozen executionmanifest.Model) bool {
	return frozen.Source != executionmanifest.ModelSourceLocalCLI && frozen.Gateway.ID == injected.GatewayID && frozen.Gateway.Revision == injected.GatewayRevision && frozen.Gateway.CredentialRevision == injected.CredentialRevision && frozen.Profile == injected.Model && frozen.Provider == injected.ProviderID && frozen.Name == injected.ModelID
}

func sameModelGatewayOrigin(injected, frozen string) bool {
	base, err := url.Parse(injected)
	if err != nil {
		return false
	}
	target, err := url.Parse(frozen)
	return err == nil && target.Host != "" && target.Scheme == base.Scheme && strings.EqualFold(target.Host, base.Host) && target.User == nil && target.RawQuery == "" && target.Fragment == ""
}
