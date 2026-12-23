package piconfig

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type nativeRPCMessage struct {
	body map[string]any
	err  error
}

type nativeRPCClient struct {
	ctx      context.Context
	input    *json.Encoder
	messages <-chan nativeRPCMessage
	sequence int
}

func nativePiRepoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	dir, err := filepath.EvalSymlinks(wd)
	if err != nil {
		dir = wd
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.work")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("cannot locate repository for native Pi integration")
		}
		dir = parent
	}
}

func nativePiCLI(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("实际 Pi 集成依赖缺失：请安装 Node.js 并在 libraries/agentruntime/npm/pi-acp 执行 npm ci")
	}
	modules := filepath.Join(nativePiRepoRoot(t), "libraries", "harness", "agentruntime", "npm", "node_modules")
	cli := filepath.Join(modules, "@earendil-works/pi-coding-agent/dist/cli.js")
	if _, err := os.Stat(cli); err != nil {
		t.Skipf("实际 Pi 集成依赖缺失：请在 libraries/agentruntime/npm/pi-acp 执行 npm ci (%v)", err)
	}
	content, err := os.ReadFile(filepath.Join(modules, "@earendil-works/pi-ai/package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var dependency struct{ Version string }
	if err := json.Unmarshal(content, &dependency); err != nil {
		t.Fatal(err)
	}
	if dependency.Version != "1.6.1" {
		t.Fatalf("native Pi version = %s, want pinned 1.6.1", dependency.Version)
	}
	return cli
}

func writeNativePiConfig(t *testing.T, models []Model) string {
	t.Helper()
	directory := t.TempDir()
	files, err := Build(Request{Models: models, Primary: models[0].Route})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(directory, file.Path), file.Content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

func startNativePi(t *testing.T, cli string, models []Model) *nativeRPCClient {
	t.Helper()
	directory := writeNativePiConfig(t, models)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	command := exec.CommandContext(ctx, "node", cli, "--mode", "rpc", "--no-extensions", "--no-skills", "--no-prompt-templates", "--no-themes", "--no-session")
	command.Dir = directory
	command.Env = nativePiEnvironment(directory)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdin, err := command.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	messages := make(chan nativeRPCMessage, 128)
	scanned := make(chan struct{})
	go scanNativeRPC(ctx, stdout, messages, scanned)
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()
	t.Cleanup(func() {
		cancel()
		// 取消会终止 CLI；关闭输入只负责释放本测试拥有的管道。
		_ = stdin.Close()
		<-finished
		<-scanned
		if t.Failed() {
			t.Logf("native Pi stderr: %s", stderr.String())
		}
	})
	return &nativeRPCClient{ctx: ctx, input: json.NewEncoder(stdin), messages: messages}
}

func nativePiEnvironment(directory string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + directory, "XDG_CONFIG_HOME=" + directory,
		"PI_CODING_AGENT_DIR=" + directory, "PI_OFFLINE=1", "FUSION_PI_TEST_KEY=offline-test-key"}
}

func scanNativeRPC(ctx context.Context, output io.Reader, messages chan<- nativeRPCMessage, scanned chan<- struct{}) {
	defer close(scanned)
	defer close(messages)
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 2*1024*1024)
	for scanner.Scan() {
		var body map[string]any
		err := json.Unmarshal(scanner.Bytes(), &body)
		select {
		case messages <- nativeRPCMessage{body: body, err: err}:
		case <-ctx.Done():
			return
		}
	}
	if err := scanner.Err(); err != nil {
		select {
		case messages <- nativeRPCMessage{err: err}:
		case <-ctx.Done():
		}
	}
}

func (client *nativeRPCClient) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case message, open := <-client.messages:
		if !open {
			t.Fatal("native Pi stdout closed before expected RPC response/event")
		}
		if message.err != nil {
			t.Fatalf("decode native Pi stdout: %v", message.err)
		}
		return message.body
	case <-client.ctx.Done():
		t.Fatalf("waiting for native Pi RPC: %v", client.ctx.Err())
		return nil
	}
}

func (client *nativeRPCClient) call(t *testing.T, command string, fields map[string]any) map[string]any {
	t.Helper()
	message := client.response(t, command, fields)
	if message["success"] != true {
		t.Fatalf("native Pi %s failed: %#v", command, message)
	}
	data, _ := message["data"].(map[string]any)
	return data
}

func (client *nativeRPCClient) response(t *testing.T, command string, fields map[string]any) map[string]any {
	t.Helper()
	client.sequence++
	id := fmt.Sprintf("native-%d", client.sequence)
	input := map[string]any{"id": id, "type": command}
	maps.Copy(input, fields)
	if err := client.input.Encode(input); err != nil {
		t.Fatalf("write native Pi %s: %v", command, err)
	}
	for {
		message := client.next(t)
		if message["type"] != "response" || message["id"] != id {
			continue
		}
		return message
	}
}

func (client *nativeRPCClient) awaitAgentEnd(t *testing.T) {
	t.Helper()
	for {
		event := client.next(t)
		if event["type"] == "message_end" {
			assertNativeAssistant(t, event["message"])
		}
		if event["type"] == "agent_end" {
			messages, ok := event["messages"].([]any)
			if !ok || len(messages) == 0 {
				t.Fatalf("agent ended without a response: %#v", event)
			}
			assertNativeAssistant(t, messages[len(messages)-1])
			return
		}
	}
}

func assertNativeAssistant(t *testing.T, value any) {
	t.Helper()
	message, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("invalid native message: %#v", value)
	}
	if message["role"] != "assistant" {
		return
	}
	if message["stopReason"] != "stop" {
		t.Fatalf("native Pi provider did not complete successfully: %#v", message)
	}
}

// 返回各协议的完整终止事件，使验收覆盖请求发送与 Pi 的正常收敛。
func nativeSSE(protocol string) string {
	switch protocol {
	case ProtocolOpenAIChatCompletions:
		return "data: {\"id\":\"chat-local\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OK\"},\"finish_reason\":null}]}\n\n" +
			"data: {\"id\":\"chat-local\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n" +
			"data: [DONE]\n\n"
	case ProtocolAnthropicMessages:
		return nativeAnthropicSSE()
	default:
		return "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_local\",\"status\":\"completed\",\"output\":[{\"id\":\"msg_local\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"OK\",\"annotations\":[]}]}],\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n"
	}
}

func nativeAnthropicSSE() string {
	events := []string{
		`{"type":"message_start","message":{"id":"msg_local","type":"message","role":"assistant","model":"local","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"OK"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":1}}`,
		`{"type":"message_stop"}`,
	}
	var result strings.Builder
	for _, data := range events {
		var event struct{ Type string }
		// 上面的固定事件必须是合法 JSON，类型名由同一事件载荷读取。
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			panic(err)
		}
		fmt.Fprintf(&result, "event: %s\ndata: %s\n\n", event.Type, data)
	}
	return result.String()
}

func TestNativePiRestoresThinkingLevel(t *testing.T) {
	cli := nativePiCLI(t)
	model := nativeModel("gpt-6.1-sol", ProtocolOpenAIResponses, "http://127.0.0.1:1")
	directory := writeNativePiConfig(t, []Model{model})
	core := filepath.Join(filepath.Dir(cli), "core")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "node", "--input-type=module", "-e", nativeRestoreScript, core, directory)
	command.Dir = directory
	command.Env = nativePiEnvironment(directory)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("native Pi SDK restore: %v\n%s", err, output)
	}
	if strings.TrimSpace(string(output)) != "native restore passed" {
		t.Fatalf("native Pi SDK restore did not finish: %s", output)
	}
}

// 从 Build 的真实 models.json 装配 ModelRuntime，以内存 SessionManager 避免会话落盘。
const nativeRestoreScript = `
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';
const core = pathToFileURL(process.argv[1] + '/');
const cwd = process.argv[2];
const load = name => import(new URL(name + '.js', core));
const {createAgentSession} = await load('sdk');
const {ModelRuntime} = await load('model-runtime');
const {AuthStorage} = await load('auth-storage');
const {InMemoryCodingAgentModelsStore} = await load('models-store');
const {SettingsManager} = await load('settings-manager');
const {SessionManager} = await load('session-manager');
const {DefaultResourceLoader} = await load('resource-loader');
const runtime = await ModelRuntime.create({modelsPath:cwd + '/models.json',
  credentials:AuthStorage.inMemory(),modelsStore:new InMemoryCodingAgentModelsStore(),allowModelNetwork:false});
const settings = SettingsManager.inMemory(JSON.parse(await readFile(cwd + '/settings.json','utf8')));
const manager = SessionManager.inMemory(cwd);
const options = () => ({cwd,agentDir:cwd,modelRuntime:runtime,sessionManager:manager,
  settingsManager:settings,tools:[],resourceLoader:new DefaultResourceLoader({cwd,
  agentDir:cwd,settingsManager:settings,noExtensions:true,noSkills:true,noContextFiles:true})});
let {session} = await createAgentSession(options());
assert.equal(session.thinkingLevel,'default');
session.setThinkingLevel('max');
manager.appendMessage({role:'user',content:'offline restore marker',timestamp:0});
session.dispose();
settings.setDefaultThinkingLevel('low');
({session} = await createAgentSession(options()));
assert.equal(session.model.id,'gpt-6.1-sol');
assert.equal(session.thinkingLevel,'max');
session.dispose();
manager.appendThinkingLevelChange('off');
({session} = await createAgentSession(options()));
assert.equal(session.thinkingLevel,'off');
session.dispose();
manager.appendThinkingLevelChange('default');
({session} = await createAgentSession(options()));
assert.equal(session.thinkingLevel,'default');
session.dispose();
console.log('native restore passed');
`
