package automation

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"

	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// 模型凭据的来源。流程的全部运行都使用流程所在工作区的工作区密钥；
// 工作区没有密钥时使用平台密钥。
const (
	CredentialSourceWorkspace = "workspace"
	CredentialSourcePlatform  = "platform"
)

// ModelKeySeparator 分隔节点 Model 字段中的网关 ID 和模型逻辑名。
const ModelKeySeparator = "::"

// redacted 是密钥在文本和日志中的替代值。
const redacted = "[REDACTED]"

// ModelKey 返回节点 Model 字段的值，格式是 <网关 ID>::<模型逻辑名>。
func ModelKey(gatewayID, model string) string {
	return gatewayID + ModelKeySeparator + model
}

// ParseModelKey 把节点 Model 字段拆成网关 ID 和模型逻辑名。
func ParseModelKey(key string) (gatewayID, model string, err error) {
	gatewayID, model, ok := strings.Cut(key, ModelKeySeparator)
	if !ok || gatewayID == "" || model == "" || strings.Contains(model, ModelKeySeparator) {
		return "", "", fmt.Errorf("model key %q must have the form <gateway>::<model>", key)
	}
	return gatewayID, model, nil
}

// NodeModels 按尝试顺序返回节点可能使用的模型：固定模型，或模型池的主模型和备用模型。
func NodeModels(node Node) []string {
	if node.ModelMode == "pool" && node.FallbackModel != "" {
		return []string{node.Model, node.FallbackModel}
	}
	return []string{node.Model}
}

// DefinitionModels 返回定义中全部节点用到的模型，去重并排序。
func DefinitionModels(def Definition) []string {
	models := []string{}
	for _, node := range def.Graph.WorkNodes {
		for _, model := range NodeModels(node) {
			if model != "" && !slices.Contains(models, model) {
				models = append(models, model)
			}
		}
	}
	slices.Sort(models)
	return models
}

// Secret 是只在内存和执行请求中出现的密钥。JSON 编码保留原值，因为执行请求要把它传给 Worker；
// 文本格式化和 slog 只输出 [REDACTED]。持久化的结构（Run、NodeResult、Revision）不得包含 Secret。
type Secret string

// String 在 fmt 的 %v、%s、%q 和 %x 中隐藏密钥。
func (Secret) String() string { return redacted }

// GoString 在 fmt 的 %#v 中隐藏密钥。
func (Secret) GoString() string { return redacted }

// LogValue 在 slog 中隐藏密钥。
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }

// Reveal 返回原值。只在调用模型或 Worker 时使用。
func (s Secret) Reveal() string { return string(s) }

// PricingRates 是每百万 Token 的美元单价。JSON 字段与 libraries/llm-pricing 的 Prices 一致。
type PricingRates struct {
	Input      float64 `json:"inputUsdPerMillion,omitempty"`
	Output     float64 `json:"outputUsdPerMillion,omitempty"`
	Reasoning  float64 `json:"reasoningUsdPerMillion,omitempty"`
	CacheRead  float64 `json:"cacheReadUsdPerMillion,omitempty"`
	CacheWrite float64 `json:"cacheWriteUsdPerMillion,omitempty"`
	// LongContext 是可选的长上下文档。没有这一档时省略字段，所以旧 Worker 仍能解码请求。
	LongContext *LongContextRates `json:"longContext,omitempty"`
}

// LongContextRates 是长上下文档：一次调用的总输入超过 ThresholdTokens 时整次调用使用这一档，
// 为零的单价沿用基础价。JSON 字段与 libraries/llm-pricing 的 LongContextPrices 一致。
type LongContextRates struct {
	ThresholdTokens int64   `json:"thresholdTokens"`
	Input           float64 `json:"inputUsdPerMillion,omitempty"`
	Output          float64 `json:"outputUsdPerMillion,omitempty"`
	Reasoning       float64 `json:"reasoningUsdPerMillion,omitempty"`
	CacheRead       float64 `json:"cacheReadUsdPerMillion,omitempty"`
	CacheWrite      float64 `json:"cacheWriteUsdPerMillion,omitempty"`
}

// PricingSnapshot 是准入时冻结的价格。JSON 字段与 libraries/llm-pricing 的 Snapshot 一致，
// 所以两边可以直接做 JSON 转换。
type PricingSnapshot struct {
	ReleaseID string       `json:"releaseId,omitempty"`
	Currency  string       `json:"currency,omitempty"`
	Unit      string       `json:"unit,omitempty"`
	Prices    PricingRates `json:"prices"`
}

// Available 报告是否配置了至少一个正单价。设置了预算的 Run 只接受有价格的模型。
func (p PricingSnapshot) Available() bool {
	r := p.Prices
	return r.Input > 0 || r.Output > 0 || r.Reasoning > 0 || r.CacheRead > 0 || r.CacheWrite > 0
}

// ModelBinding 是 Run 准入时冻结的一个模型身份。它不含密钥和端点地址，
// 可以写入 Run 并返回给浏览器。派发和恢复都按 CredentialSource 与 CredentialRevision
// 解密同一版本的凭据；GatewayRevision 记录准入时网关目录的版本。
type ModelBinding struct {
	// Ref 是节点 Model 字段的值，等于 ModelKey(GatewayID, Model)。
	Ref string `json:"ref"`
	// RuntimeID 限定协议绑定的消费者；为空时保留旧 Run 的共享绑定。
	RuntimeID  string `json:"runtimeId,omitempty"`
	GatewayID  string `json:"gatewayId"`
	Model      string `json:"model"`
	ModelID    string `json:"modelId"`
	ProviderID string `json:"providerId,omitempty"`
	Protocol   string `json:"protocol"`
	modelv1.Capabilities
	Pricing            PricingSnapshot `json:"pricing"`
	GatewayRevision    uint64          `json:"gatewayRevision"`
	CredentialRevision uint64          `json:"credentialRevision"`
	CredentialSource   string          `json:"credentialSource"`
}

// Validate 检查绑定的身份、协议、来源和版本号。
func (b ModelBinding) Validate() error {
	gatewayID, model, err := ParseModelKey(b.Ref)
	if err != nil {
		return err
	}
	if gatewayID != b.GatewayID || model != b.Model {
		return fmt.Errorf("model binding %q does not match its gateway and model", b.Ref)
	}
	if b.ModelID == "" || b.Protocol == "" {
		return fmt.Errorf("model binding %q requires modelId and protocol", b.Ref)
	}
	if b.CredentialSource != CredentialSourceWorkspace && b.CredentialSource != CredentialSourcePlatform {
		return fmt.Errorf("model binding %q has unknown credential source %q", b.Ref, b.CredentialSource)
	}
	if b.GatewayRevision == 0 || b.CredentialRevision == 0 {
		return fmt.Errorf("model binding %q requires gateway and credential revisions", b.Ref)
	}
	return nil
}

// ModelCredential 是控制面在派发或恢复时为一个模型解析的凭据。它只出现在 ExecuteRequest 中：
// Worker 只放在内存，不写入 journal、日志、磁盘或子进程以外的地方。
type ModelCredential struct {
	ModelBinding
	// BaseURL 是按协议生成的运行时地址，与控制面 llmgateway.ResolvedModel.BaseURL 相同。
	BaseURL string `json:"baseUrl"`
	Secret  Secret `json:"secret"`
}

// String 在 fmt 中只输出非敏感身份。
func (c ModelCredential) String() string {
	return fmt.Sprintf("ModelCredential{ref=%s source=%s credentialRevision=%d secret=%s}", c.Ref, c.CredentialSource, c.CredentialRevision, redacted)
}

// GoString 在 fmt 的 %#v 中隐藏密钥。
func (c ModelCredential) GoString() string { return c.String() }

// LogValue 在 slog 中只输出非敏感身份。
func (c ModelCredential) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("ref", c.Ref),
		slog.String("credentialSource", c.CredentialSource),
		slog.Uint64("gatewayRevision", c.GatewayRevision),
		slog.Uint64("credentialRevision", c.CredentialRevision),
	)
}

// Binding 返回不含端点和密钥的冻结身份。
func (c ModelCredential) Binding() ModelBinding { return c.ModelBinding }

// Validate 检查绑定，并要求端点和密钥都不为空。
func (c ModelCredential) Validate() error {
	if err := c.Binding().Validate(); err != nil {
		return err
	}
	if c.BaseURL == "" || c.Secret == "" {
		return fmt.Errorf("model credential %q requires baseUrl and secret", c.Ref)
	}
	return nil
}

// CheckModelBindings 检查 Run 冻结的模型绑定：每个绑定有效，不重复，并且正好覆盖定义用到的模型。
func CheckModelBindings(def Definition, bindings []ModelBinding) error {
	for _, binding := range bindings {
		if err := binding.Validate(); err != nil {
			return err
		}
	}
	return checkModelCoverage(def, bindings)
}

// CheckModelCredentials 检查执行请求下发的凭据：每个凭据有效，不重复，并且正好覆盖定义用到的模型。
// Worker 没有自己的模型配置，所以定义用到模型而请求没有凭据时返回错误。
func CheckModelCredentials(def Definition, credentials []ModelCredential) error {
	bindings := make([]ModelBinding, 0, len(credentials))
	for _, credential := range credentials {
		if err := credential.Validate(); err != nil {
			return err
		}
		bindings = append(bindings, credential.Binding())
	}
	return checkModelCoverage(def, bindings)
}

// checkModelCoverage 按模型和 Runtime 校验绑定；历史未限定 Runtime 的绑定仍可共享。
func checkModelCoverage(def Definition, bindings []ModelBinding) error {
	seen := map[[2]string]bool{}
	for _, binding := range bindings {
		key := [2]string{binding.Ref, binding.RuntimeID}
		if seen[key] {
			return fmt.Errorf("model is listed twice")
		}
		seen[key] = true
	}
	used := map[int]bool{}
	for _, node := range def.Graph.WorkNodes {
		for _, ref := range NodeModels(node) {
			if ref == "" {
				continue
			}
			index := modelBindingIndex(bindings, ref, node.RuntimeID)
			if index < 0 {
				return fmt.Errorf("model %q has no credential for runtime %q", ref, node.RuntimeID)
			}
			used[index] = true
		}
	}
	if len(used) != len(bindings) {
		return fmt.Errorf("model credentials list a model that no node uses")
	}
	return nil
}

// ModelCredential 返回请求中 ref 对应的凭据。
func (r ExecuteRequest) ModelCredential(ref, runtimeID string) (ModelCredential, bool) {
	bindings := make([]ModelBinding, len(r.Models))
	for index, credential := range r.Models {
		bindings[index] = credential.Binding()
	}
	if index := modelBindingIndex(bindings, ref, runtimeID); index >= 0 {
		return r.Models[index], true
	}
	return ModelCredential{}, false
}

// ModelBinding 返回 Run 冻结的 ref 对应的模型绑定。
func (r Run) ModelBinding(ref, runtimeID string) (ModelBinding, bool) {
	if index := modelBindingIndex(r.Models, ref, runtimeID); index >= 0 {
		return r.Models[index], true
	}
	return ModelBinding{}, false
}

func modelBindingIndex(bindings []ModelBinding, ref, runtimeID string) int {
	fallback := -1
	for index, binding := range bindings {
		if binding.Ref != ref {
			continue
		}
		if binding.RuntimeID == runtimeID {
			return index
		}
		if binding.RuntimeID == "" {
			fallback = index
		}
	}
	return fallback
}

// WithoutTransientCredentials 返回不含任何临时凭据的副本：模型凭据、包下载凭据、
// MCP 端点和已解析的环境值。需要记录或持久化请求内容时，只能使用这个副本。
func (r ExecuteRequest) WithoutTransientCredentials() ExecuteRequest {
	r.Authorization = nil
	r.Models = nil
	r.Downloads = nil
	if r.Nodes != nil {
		nodes := make([]NodeMaterialization, len(r.Nodes))
		for i, node := range r.Nodes {
			node.MCPEndpoints, node.Values, node.LarkCLI, node.GitCredentials = nil, nil, nil, nil
			nodes[i] = node
		}
		r.Nodes = nodes
	}
	return r
}

// String 在 fmt 中只输出请求身份，不输出凭据、输入或节点物料。
func (r ExecuteRequest) String() string {
	return fmt.Sprintf("ExecuteRequest{runId=%s workspaceId=%s revision=%s models=%d}", r.RunID, r.WorkspaceID(), r.Revision.Digest, len(r.Models))
}

// GoString 在 fmt 的 %#v 中隐藏凭据。
func (r ExecuteRequest) GoString() string { return r.String() }

// LogValue 在 slog 中只输出请求身份。
func (r ExecuteRequest) LogValue() slog.Value {
	return slog.GroupValue(slog.String("runId", r.RunID), slog.String("workspaceId", r.WorkspaceID()), slog.Int("models", len(r.Models)))
}
