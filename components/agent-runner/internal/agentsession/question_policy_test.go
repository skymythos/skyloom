package agentsession

import (
	"encoding/json"
	"strings"
	"testing"
)

// 检查真实 Codex 发到模型的 developer 消息，能捕获 Default 模式再次注入文本提问策略。
func assertNativeQuestionPolicy(t *testing.T, request any) {
	t.Helper()
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Input []struct {
			Role    string
			Content json.RawMessage
		}
		Tools []struct{ Type, Name string }
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	foundPolicy, foundNavigation, foundDelivery := false, false, false
	for _, message := range body.Input {
		if message.Role != "developer" {
			continue
		}
		foundNavigation = foundNavigation || strings.Contains(string(message.Content), "SkyMythos 代码导航执行规则")
		foundDelivery = foundDelivery || strings.Contains(string(message.Content), "SkyMythos 代码交付执行规则")
		foundPolicy = foundPolicy || strings.Contains(string(message.Content), "Fusion 结构化提问规则")
		if strings.Contains(string(message.Content), "ask the user directly with a concise plain-text question") {
			t.Error("Default 模式仍要求文本提问，与平台结构化提问冲突")
		}
	}
	if !foundNavigation {
		t.Error("真实模型请求缺少 CodeGraph developer 指令")
	}
	if !foundDelivery {
		t.Error("真实模型请求缺少默认 PR/MR 交付 developer 指令")
	}
	if !foundPolicy {
		t.Error("真实模型请求缺少平台结构化提问 developer 指令")
	}
	foundQuestion := false
	for _, tool := range body.Tools {
		foundQuestion = foundQuestion || tool.Name == "request_user_input"
	}
	if !foundQuestion {
		t.Error("Default 模式未提供原生结构化提问能力")
	}
}
