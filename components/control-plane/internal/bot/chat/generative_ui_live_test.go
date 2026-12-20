package workspaceagent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	agentbotremote "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/remote"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestLiveGenerativeUI 使用显式开关和安装点配置调用真实模型。默认测试不访问网络。
// 测试只允许无写入的展示工具，输出为合成算术结果，不读取业务会话或伪造用户身份。
func TestLiveGenerativeUI(t *testing.T) {
	if os.Getenv("FUSION_GENUI_LIVE") != "1" {
		t.Skip("real provider verification is opt-in")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	model, runtime := liveUIRuntime(t, ctx)
	var artifacts []workspaceagent.UIArtifact
	tools, err := workspaceagent.PresentationTools(func(value workspaceagent.UIArtifact) { artifacts = append(artifacts, value) })
	if err != nil {
		t.Fatal("build production presentation tool")
	}
	result, err := runtime.Run(ctx, agentruntime.RuntimeRequest{
		Protocol: model.Protocol, BaseURL: model.BaseURL, APIKey: model.APIKey, Model: model.Model,
		MaxOutputTokens: 4096, TurnID: "genui-live-verification", WorkspaceID: "genui-live-verification",
		SystemPrompt:    "You are verifying a read-only UI presentation tool. Call skymythos_ui_present__v1 exactly once. Use only Summary and Metric components with explicit stable keys. Use schemaVersion fusion.ui/1 and catalogVersion fusion.console/1. Summary props are title and text. Metric props are label, value and optional unit. Do not include source, identity or revision. After the tool succeeds reply briefly. No other tools or actions are allowed.",
		UserMessage:     "计算14、27、38的总和。调用展示工具，生成一个中文Summary解释计算结果和一个Metric显示总和。spec.root是含两个组件的数组，每个组件包含component、key、props。不重复抄示例，自己完成计算。",
		AdditionalTools: tools, Budget: agentruntime.RuntimeBudget{Timeout: 120 * time.Second, MaxModelCalls: 3, MaxToolCalls: 1},
	})
	if err != nil {
		t.Fatalf("real provider/model-tool invocation failed: stage=%s reason=%s status=%d transport=%s modelCalls=%d", result.Presentation.FailureStage, result.Presentation.FailureReason, result.Presentation.FailureStatusCode, result.Presentation.FailureTransportCode, result.Usage.ModelCalls)
	}
	if len(artifacts) != 1 || result.Usage.ToolCalls != 1 {
		t.Fatalf("expected one collected production UI: artifacts=%d toolCalls=%d modelCalls=%d", len(artifacts), result.Usage.ToolCalls, result.Usage.ModelCalls)
	}
	if artifacts[0].ToolCallID == "" {
		t.Fatal("production UI lost source tool call identity")
	}
	validateLiveUI(t, artifacts[0].Candidate)
	path := os.Getenv("FUSION_GENUI_LIVE_OUTPUT")
	if path != "" {
		if !filepath.IsAbs(path) {
			t.Fatal("artifact output must use an explicit absolute path")
		}
		if err := os.WriteFile(path, artifacts[0].Candidate, 0600); err != nil {
			t.Fatal("save synthetic generated UI artifact")
		}
	}
	t.Logf("realProvider=true toolCalls=%d modelCalls=%d inputTokens=%d outputTokens=%d schema=fusion.ui/1 arithmetic=79", result.Usage.ToolCalls, result.Usage.ModelCalls, result.Usage.InputTokens, result.Usage.OutputTokens)
}

func liveUIRuntime(t *testing.T, ctx context.Context) (modelconfig.FrozenModel, agentruntime.Runtime) {
	t.Helper()
	for _, key := range []string{"FUSION_DATABASE_URL", "FUSION_ENCRYPTION_KEY_FILE"} {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			t.Fatalf("missing configured %s", key)
		}
	}
	pool, err := pgxpool.New(ctx, os.Getenv("FUSION_DATABASE_URL"))
	if err != nil {
		t.Fatal("open model registry")
	}
	t.Cleanup(pool.Close)
	key, err := llmgateway.LoadEncryptionKey(os.Getenv("FUSION_ENCRYPTION_KEY_FILE"))
	if err != nil {
		t.Fatal("load configured encryption key")
	}
	keys, err := llmgateway.NewAESKeyProvider("local-v1", key)
	if err != nil {
		t.Fatal("open configured key provider")
	}
	resolver, err := workspaceagent.NewPlatformModelResolver(llmgateway.NewService(llmgateway.NewPostgresRepository(pool), keys))
	if err != nil {
		t.Fatal("open platform model resolver")
	}
	lock, err := resolver.Lock(ctx)
	if err != nil {
		t.Fatal("lock configured model")
	}
	model, err := resolver.Resolve(ctx, lock)
	if err != nil {
		t.Fatal("resolve configured model")
	}
	if os.Getenv("FUSION_GENUI_LIVE_RUNTIME") == "local" {
		runtime, createErr := eino.New()
		if createErr != nil {
			t.Fatal("create current-source model runtime")
		}
		t.Log("runtime=current-source-local")
		return model, runtime
	}
	token, err := agentbotremote.LoadTokenFile(os.Getenv("FUSION_AGENT_BOT_TOKEN_FILE"))
	if err != nil {
		t.Fatal("load configured runtime credential")
	}
	client, err := agentbotremote.NewClient(agentbotremote.ClientConfig{Endpoint: os.Getenv("FUSION_AGENT_BOT_ENDPOINT"), Token: token, CAFile: os.Getenv("FUSION_AGENT_BOT_CA_FILE")})
	if err != nil {
		t.Fatal("connect configured runtime")
	}
	t.Cleanup(func() { _ = client.Close() })
	t.Log("runtime=configured-remote")
	return model, client
}

func validateLiveUI(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var envelope struct {
		SchemaVersion  string `json:"schemaVersion"`
		CatalogVersion string `json:"catalogVersion"`
		Spec           struct {
			Root []struct {
				Component string         `json:"component"`
				Key       string         `json:"key"`
				Props     map[string]any `json:"props"`
			} `json:"root"`
		} `json:"spec"`
	}
	if len(raw) > 64<<10 || json.Unmarshal(raw, &envelope) != nil {
		t.Fatal("model artifact is not bounded JSON")
	}
	if envelope.SchemaVersion != "fusion.ui/1" || envelope.CatalogVersion != "fusion.console/1" || len(envelope.Spec.Root) != 2 {
		t.Fatal("model artifact schema/catalog/root mismatch")
	}
	summary, metric := false, false
	seen := map[string]bool{}
	for _, node := range envelope.Spec.Root {
		if node.Key == "" || seen[node.Key] {
			t.Fatal("model nodes need unique stable keys")
		}
		seen[node.Key] = true
		switch node.Component {
		case "Summary":
			text, ok := node.Props["text"].(string)
			summary = ok && strings.TrimSpace(text) != ""
		case "Metric":
			metric = node.Props["value"] == float64(79)
		default:
			t.Fatal("model emitted component outside this verification vocabulary")
		}
	}
	if !summary || !metric {
		t.Fatal("model UI did not explain and calculate the expected sum")
	}
}
