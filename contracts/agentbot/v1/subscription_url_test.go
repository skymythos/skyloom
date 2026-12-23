package agentbotv1

import (
	"net/url"
	"testing"
)

func TestNativeAuthorizationRequiresOfficialOriginAndSandboxCallback(t *testing.T) {
	openAIAuthURL := func(origin, clientID, callback string) string {
		values := url.Values{
			"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {callback},
			"state": {"state"}, "nonce": {"nonce"}, "code_challenge": {"challenge"}, "code_challenge_method": {"S256"},
		}
		return origin + "?" + values.Encode()
	}
	claudeAuthURL := func(origin, callback string) string {
		values := url.Values{
			"redirect_uri": {callback}, "state": {"state"}, "code_challenge": {"challenge"},
		}
		return origin + "?" + values.Encode()
	}
	openAI := "https://auth.openai.com/api/accounts/authorize"
	claude := "https://claude.com/cai/oauth/authorize"
	for _, tc := range []struct {
		name, provider, value string
		valid                 bool
	}{
		{"OpenAI dynamic SIWC", OpenAISubscriptionProvider, openAIAuthURL(openAI, "dynamic_agent_client", "http://127.0.0.1:1455/auth/callback"), true},
		{"OpenAI issued SIWC", OpenAISubscriptionProvider, openAIAuthURL(openAI, "oaiapp_abc", "http://127.0.0.1:19876/auth/callback"), true},
		{"OpenAI localhost rejected", OpenAISubscriptionProvider, openAIAuthURL(openAI, "dynamic_agent_client", "http://localhost:1455/auth/callback"), false},
		{"OpenAI wrong path", OpenAISubscriptionProvider, openAIAuthURL("https://auth.openai.com/oauth/authorize", "dynamic_agent_client", "http://127.0.0.1:1455/auth/callback"), false},
		{"OpenAI lookalike", OpenAISubscriptionProvider, openAIAuthURL("https://auth.openai.com.example.test/api/accounts/authorize", "dynamic_agent_client", "http://127.0.0.1:1455/auth/callback"), false},
		{"Claude callback", ClaudeSubscriptionProvider, claudeAuthURL(claude, "http://localhost:42361/callback"), true},
		{"Claude manual callback", ClaudeSubscriptionProvider, claudeAuthURL(claude, "https://platform.claude.com/oauth/code/callback"), false},
		{"duplicate callback", ClaudeSubscriptionProvider, claudeAuthURL(claude, "http://localhost:42361/callback") + "&redirect_uri=https://other.test", false},
		{"AGY oauth2callback localhost", AGYSubscriptionProvider, claudeAuthURL("https://accounts.google.com/o/oauth2/v2/auth", "http://localhost:42361/oauth2callback"), true},
		{"AGY oauth2callback loopback", AGYSubscriptionProvider, claudeAuthURL("https://accounts.google.com/o/oauth2/auth", "http://127.0.0.1:42361/callback"), true},
		{"AGY external callback rejected", AGYSubscriptionProvider, claudeAuthURL("https://accounts.google.com/o/oauth2/v2/auth", "https://evil.example/oauth2callback"), false},
		{"AGY lookalike host rejected", AGYSubscriptionProvider, claudeAuthURL("https://accounts.google.com.evil.test/o/oauth2/v2/auth", "http://localhost:42361/oauth2callback"), false},
		{"Qwen device auth", QwenSubscriptionProvider, "https://chat.qwen.ai/authorize?user_code=DEMO", true},
		{"Qwen user info", QwenSubscriptionProvider, "https://chat.qwen.ai@other.test/authorize", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ValidSubscriptionAuthorizationURL(tc.provider, tc.value) != tc.valid {
				t.Fatalf("authorization validation result should be %t", tc.valid)
			}
			status := SubscriptionStatus{Provider: tc.provider, State: "pending", AuthorizationURL: tc.value}
			if (status.Validate() == nil) != tc.valid {
				t.Fatalf("pending status validation result should be %t", tc.valid)
			}
			status.State = "connected"
			if status.Validate() == nil {
				t.Fatal("connected status exposed a login link")
			}
		})
	}
}

func TestParseSubscriptionCallbackURL(t *testing.T) {
	for _, tc := range []struct {
		name, provider, value string
		valid                 bool
	}{
		{"OpenAI code", OpenAISubscriptionProvider, "http://127.0.0.1:1455/auth/callback?code=c1&state=s1&client_id=oaiapp_1", true},
		{"OpenAI trimmed", OpenAISubscriptionProvider, "  http://127.0.0.1:1455/auth/callback?error=access_denied&state=s1 \n", true},
		{"OpenAI localhost rejected", OpenAISubscriptionProvider, "http://localhost:1455/auth/callback?code=c1&state=s1", false},
		{"OpenAI external host rejected", OpenAISubscriptionProvider, "https://evil.example/auth/callback?code=c1&state=s1", false},
		{"OpenAI privileged port", OpenAISubscriptionProvider, "http://127.0.0.1:80/auth/callback?code=c1&state=s1", false},
		{"OpenAI missing state", OpenAISubscriptionProvider, "http://127.0.0.1:1455/auth/callback?code=c1", false},
		{"OpenAI duplicate state", OpenAISubscriptionProvider, "http://127.0.0.1:1455/auth/callback?code=c1&state=s1&state=s2", false},
		{"Claude localhost", ClaudeSubscriptionProvider, "http://localhost:45781/callback?code=c1&state=s1", true},
		{"Claude loopback IP", ClaudeSubscriptionProvider, "http://127.0.0.1:45781/callback?code=c1&state=s1", true},
		{"Claude wrong path", ClaudeSubscriptionProvider, "http://localhost:45781/auth/callback?code=c1&state=s1", false},
		{"AGY oauth2callback localhost", AGYSubscriptionProvider, "http://localhost:45781/oauth2callback?code=c1&state=s1", true},
		{"AGY callback loopback IP", AGYSubscriptionProvider, "http://127.0.0.1:45781/callback?code=c1&state=s1", true},
		{"AGY wrong path", AGYSubscriptionProvider, "http://localhost:45781/auth/callback?code=c1&state=s1", false},
		{"AGY missing state", AGYSubscriptionProvider, "http://localhost:45781/oauth2callback?code=c1", false},
		{"Qwen unsupported", QwenSubscriptionProvider, "http://127.0.0.1:1455/auth/callback?code=c1&state=s1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseSubscriptionCallbackURL(tc.provider, tc.value)
			if (err == nil) != tc.valid {
				t.Fatalf("ParseSubscriptionCallbackURL(%q) err=%v want valid=%t", tc.value, err, tc.valid)
			}
			if tc.valid && parsed == nil {
				t.Fatal("expected parsed URL")
			}
		})
	}
}

func TestValidateSubscriptionModels(t *testing.T) {
	openAIModel := Model{ProviderID: OpenAISubscriptionProvider, ModelID: "gpt-6.1-sol", Protocol: "openai-responses", SubscriptionRevision: "rev-1"}
	for _, rt := range []string{"pi", "codex"} {
		if err := openAIModel.ValidateSubscription(rt); err != nil {
			t.Fatalf("OpenAI subscription model rejected for %s: %v", rt, err)
		}
	}
	if err := openAIModel.ValidateSubscription("claude"); err == nil {
		t.Fatal("OpenAI subscription model accepted for claude")
	}
	qwenModel := Model{ProviderID: QwenSubscriptionProvider, ModelID: "qwen-plus", Protocol: "openai-chat-completions", SubscriptionRevision: "rev-1"}
	if err := qwenModel.ValidateSubscription("qwen"); err != nil {
		t.Fatalf("Qwen subscription model rejected: %v", err)
	}
	if err := qwenModel.ValidateSubscription("pi"); err == nil {
		t.Fatal("Qwen subscription model accepted for pi")
	}
}
