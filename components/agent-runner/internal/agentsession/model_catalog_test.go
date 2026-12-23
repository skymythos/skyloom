package agentsession

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	core "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

func TestModelCatalogKeepsNativeCapabilitiesAndAddsConservativeGatewayModel(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "bundled.json")
	const native = `{"slug":"native-model","base_instructions":"原生指令","supported_reasoning_levels":[{"effort":"high"}],"context_window":272000,"vendor_extension":{"preserve":true}}`
	if err := os.WriteFile(path, []byte(`{"models":[`+native+`]}`), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, err := harness.LoadCodexModelCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	model := agentbotv1.Model{ModelID: "deepseek-v4-flash", Capabilities: modelv1.Capabilities{ContextWindowTokens: 1000000}, APIKey: "private-key", BaseURL: "https://private-gateway"}
	data, err := catalog.ForModel(catalogTestModel(model))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Models) != 2 || string(result.Models[0]["base_instructions"]) != `"原生指令"` || string(result.Models[0]["vendor_extension"]) != `{"preserve":true}` {
		t.Fatalf("原生元数据丢失：%s", data)
	}
	custom := result.Models[1]
	for key, want := range map[string]string{"slug": `"deepseek-v4-flash"`, "context_window": "1000000", "max_context_window": "1000000", "supported_reasoning_levels": `[]`, "supports_parallel_tool_calls": "false", "supports_search_tool": "false", "input_modalities": `["text"]`} {
		if string(custom[key]) != want {
			t.Errorf("%s=%s，预期 %s", key, custom[key], want)
		}
	}
	if strings.Contains(string(data), model.APIKey) || strings.Contains(string(data), model.BaseURL) {
		t.Fatal("运行凭据或地址进入模型目录")
	}
	model.ModelID = "native-model"
	data, err = catalog.ForModel(catalogTestModel(model))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(data, &result)
	if len(result.Models) != 1 || string(result.Models[0]["context_window"]) != "1000000" || string(result.Models[0]["supported_reasoning_levels"]) != `[{"effort":"high"}]` {
		t.Fatalf("覆盖上下文时改变原生能力：%s", data)
	}
	if string(catalog.Models[0]) != native {
		t.Fatal("修改了共享内置目录")
	}
	model.ModelID = "unknown"
	model.ContextWindowTokens = 0
	data, _ = catalog.ForModel(catalogTestModel(model))
	result.Models = nil
	_ = json.Unmarshal(data, &result)
	if _, exists := result.Models[1]["context_window"]; exists {
		t.Fatal("缺失上下文时伪造容量")
	}
}

func TestModelCatalogRefreshesOnModelCapacityAndProcessRestore(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	// 子进程从实际启动配置和目录读取信息，防止只验证 Go 内存状态。
	checkedFixture := strings.Replace(fixture, "count=0; authenticated=False", `settings=json.loads(os.environ['CODEX_CONFIG'])
policy=settings.get('developer_instructions','')
assert 'skymythos-codegraph' in policy, 'missing platform developer instructions'
assert 'Fusion 结构化提问规则' in policy and 'skymythos_ask_user__v1' in policy
assert 'SkyMythos 代码交付执行规则' in policy and 'allow_commit_and_push' in policy
assert settings.get('features.default_mode_request_user_input') is True
assert 'features.default_mode_request_user_input = true' in open(os.path.join(os.environ['CODEX_HOME'],'config.toml')).read()
assert json.dumps(policy,ensure_ascii=False) in open(os.path.join(os.environ['CODEX_HOME'],'config.toml')).read()
catalog_path=settings['model_catalog_json']
assert json.dumps(catalog_path) in open(os.path.join(os.environ['CODEX_HOME'],'config.toml')).read()
models=json.load(open(catalog_path))['models']
model=next(m for m in models if m['slug']==settings['model'])
assert model.get('context_window')==settings.get('model_context_window')
open(os.path.join(os.getcwd(),'catalog-starts'),'a').write(json.dumps([model['slug'],model.get('context_window')])+'\n')
count=0; authenticated=False`, 1)
	checkedFixture = strings.Replace(checkedFixture, "return [", "return [ {'id':'model','category':'model','type':'select','currentValue':settings['model'],'options':[{'value':settings['model'],'name':settings['model']}]},", 1)
	checkedFixture = strings.Replace(checkedFixture, "else: mode=p.get('value')", "elif p.get('configId')!='model': mode=p.get('value')", 1)
	if err := os.WriteFile(script, []byte(checkedFixture), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Questions: &questionStoreProbe{created: make(chan struct{})}, Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}}
	manager, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { manager.Close() }()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "model-catalog-fixture-token-7c16b4a2", ModelID: "deepseek-v4-flash", Capabilities: modelv1.Capabilities{ContextWindowTokens: 1000000}}, Prompt: "one", ActionMode: "automatic"}
	run := func(id string) {
		t.Helper()
		input.TurnID = id
		events := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
		if events[len(events)-1].Kind != "completed" {
			t.Fatalf("启动失败：%+v", events)
		}
	}
	run("turn-1")
	run("turn-2")
	input.Model.ContextWindowTokens = 500000
	run("turn-3")
	input.Model.ModelID = "qwen3.8-max"
	run("turn-4")
	manager.Close()
	manager, err = newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	run("turn-5")
	workspace := filepath.Join(root, "sessions", "ws-1", "conv-1")
	starts, err := os.ReadFile(filepath.Join(workspace, "catalog-starts"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(starts), "\n") != 4 || !strings.Contains(string(starts), `["deepseek-v4-flash", 500000]`) || strings.Count(string(starts), `["qwen3.8-max", 500000]`) != 2 {
		t.Fatalf("目录未按变更/恢复刷新，或无变更时重启：%s", starts)
	}
	created, _ := os.ReadFile(filepath.Join(workspace, "new-sessions"))
	if string(created) != "new\n" {
		t.Fatalf("原生会话被重建，历史可能丢失：%s", created)
	}
	assertTreeOmits(t, workspace, input.Model.APIKey)
}

func TestModelCatalogDoesNotFollowExistingFileLinks(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			if err := prepareNativeConfigDirectories(home); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "untouched")
			if err := os.WriteFile(outside, []byte("preserve"), 0600); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{harness.CodexCatalogFile, "config.toml"} {
				path := filepath.Join(home, ".codex", name)
				var err error
				if kind == "symlink" {
					err = os.Symlink(outside, path)
				} else {
					err = os.Link(outside, path)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			m := &Manager{native: newTestNative(t)}
			if err := m.prepareModelCatalog(home, "codex", agentbotv1.Model{ModelID: "custom"}); err != nil {
				t.Fatal(err)
			}
			value, _ := os.ReadFile(outside)
			if string(value) != "preserve" {
				t.Fatal("覆盖了链接目标")
			}
			for _, name := range []string{harness.CodexCatalogFile, "config.toml"} {
				info, err := os.Lstat(filepath.Join(home, ".codex", name))
				if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
					t.Fatalf("配置文件权限/类型无效：%v %v", info, err)
				}
			}
		})
	}
}

func TestBundledModelCatalogRejectsInvalidAssets(t *testing.T) {
	t.Parallel()
	for _, data := range []string{`{}`, `{"models":[]}`, `{"models":[{}]}`, `{"models":[{"slug":"same"},{"slug":"same"}]}`} {
		path := filepath.Join(t.TempDir(), "models.json")
		_ = os.WriteFile(path, []byte(data), 0600)
		if _, err := harness.LoadCodexModelCatalog(path); err == nil {
			t.Fatalf("接受损坏内置目录：%s", data)
		}
	}
}

// 更换目录需要重启原生进程；启动失败必须返回失败终态并释放会话管理锁。
func TestModelCatalogReloadFailureReleasesSession(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}}
	manager, err := newTestManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	input := agentbotv1.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1", RuntimeID: "codex", RuntimeGeneration: 7, Model: agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m", Capabilities: modelv1.Capabilities{ContextWindowTokens: 1000000}}, Prompt: "one", ActionMode: "automatic"}
	first := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	if first[len(first)-1].Kind != "completed" {
		t.Fatalf("首轮失败：%+v", first)
	}
	manager.cfg.Commands["codex"] = []string{filepath.Join(root, "missing-command")}
	input.Model.ContextWindowTokens = 500000
	input.TurnID = "turn-2"
	failed := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	if failed[len(failed)-1].Kind != "failed" || !strings.HasPrefix(failed[len(failed)-1].ErrorCode, "session_reload") {
		t.Fatalf("恢复失败终态丢失：%+v", failed)
	}
	if manager.Active() {
		t.Fatal("失败后保留活动占用")
	}
	manager.cfg.Commands["codex"] = []string{"python3", script}
	input.TurnID = "turn-3"
	recovered := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), input)))
	if recovered[len(recovered)-1].Kind != "completed" {
		t.Fatalf("新轮次不能恢复：%+v", recovered)
	}
}

func TestUnknownModelDoesNotForceReasoningEffort(t *testing.T) {
	for _, id := range []string{"gpt-6-astra-2026-09-03", "gpt-6-astra", "deepseek-v4-flash", "qwen3.8-max"} {
		t.Run(id, func(t *testing.T) {
			m := &Manager{}
			model := agentbotv1.Model{ModelID: id}
			settings := testCatalog(t, m).Settings(t.TempDir(), catalogTestModel(model), m.modelQuestionInstructions())
			if effort, exists := settings["model_reasoning_effort"]; exists {
				t.Errorf("未知模型被强制指定推理强度：%v", effort)
			}
			data, err := testCatalog(t, m).ForModel(catalogTestModel(model))
			if err != nil {
				t.Fatal(err)
			}
			var catalog struct {
				Models []map[string]json.RawMessage `json:"models"`
			}
			if err := json.Unmarshal(data, &catalog); err != nil {
				t.Fatal(err)
			}
			if got := string(catalog.Models[0]["default_reasoning_level"]); got != "null" {
				t.Errorf("未知模型默认推理参数 = %s，预期 null", got)
			}
		})
	}
}

func TestCodexForModelAppliesInputModalities(t *testing.T) {
	m := &Manager{}
	customImageModel := agentbotv1.Model{ModelID: "custom-vision-model", Capabilities: modelv1.Capabilities{InputModalities: []string{"text", "image"}}}
	data, err := testCatalog(t, m).ForModel(catalogTestModel(customImageModel))
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, entry := range catalog.Models {
		var slug string
		_ = json.Unmarshal(entry["slug"], &slug)
		if slug != "custom-vision-model" {
			continue
		}
		found = true
		if got := string(entry["input_modalities"]); got != `["text","image"]` {
			t.Fatalf("custom model input_modalities = %s, want [\"text\",\"image\"]", got)
		}
	}
	if !found {
		t.Fatal("custom model missing from generated codex catalog")
	}
}

func testCatalog(t *testing.T, m *Manager) harness.CodexModelCatalog {
	t.Helper()
	catalog, err := harness.LoadCodexModelCatalog(m.cfg.CodexModelCatalogPath)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
func catalogTestModel(m agentbotv1.Model) core.Model {
	return core.Model{ModelID: m.ModelID, ProviderID: m.ProviderID, Protocol: m.Protocol, BaseURL: m.BaseURL, APIKey: m.APIKey, ContextWindowTokens: uint64(m.ContextWindowTokens), MaxOutputTokens: uint64(m.MaxOutputTokens), InputModalities: append([]string(nil), m.InputModalities...)}
}
