package modelbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type resolverFunc func(context.Context) (llmgateway.ResolvedModel, error)

func (f resolverFunc) ResolvePlatformAgentModel(ctx context.Context) (llmgateway.ResolvedModel, error) {
	return f(ctx)
}

func TestHandlerProxiesOnlyPlatformChatModel(t *testing.T) {
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer platform-secret" {
			t.Fatalf("upstream request = %s %s headers=%v", r.Method, r.URL.Path, r.Header)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		text := string(body)
		for _, want := range []string{`"model":"provider-model"`, `"stream":false`, `"response_format":{"type":"json_object"}`} {
			if !strings.Contains(text, want) {
				t.Fatalf("body %s missing %s", text, want)
			}
		}
		if strings.Contains(text, ModelAlias) {
			t.Fatalf("alias was forwarded: %s", text)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(validCompletion))
	}))
	defer upstream.Close()
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		return chatModel(upstream.URL + "/v1"), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(`{"model":"fusion-knowledge","messages":[{"role":"user","content":"extract"}],"temperature":0,"response_format":{"type":"json_object"}}`))
	request.Header.Set("Authorization", "Bearer bridge-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != validCompletion || response.Header().Get("X-Fusion-Request-ID") == "" || calls != 1 {
		t.Fatalf("response=%d %s calls=%d", response.Code, response.Body.String(), calls)
	}
}

func TestHandlerRejectsUnauthorizedAndUnsupportedInput(t *testing.T) {
	var calls int
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		calls++
		return chatModel("https://gateway.invalid/v1"), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, authorization, body string
		want                      int
	}{
		{"missing bearer", "", `{"model":"fusion-knowledge","messages":[{}]}`, http.StatusUnauthorized},
		{"wrong bearer", "Bearer wrong", `{"model":"fusion-knowledge","messages":[{}]}`, http.StatusUnauthorized},
		{"missing alias", "Bearer bridge-token", `{"messages":[{}]}`, http.StatusBadRequest},
		{"different model", "Bearer bridge-token", `{"model":"other","messages":[{}]}`, http.StatusBadRequest},
		{"upstream override", "Bearer bridge-token", `{"model":"fusion-knowledge","messages":[{}],"base_url":"https://attacker.invalid"}`, http.StatusBadRequest},
		{"credential override", "Bearer bridge-token", `{"model":"fusion-knowledge","messages":[{}],"api_key":"attacker"}`, http.StatusBadRequest},
		{"streaming", "Bearer bridge-token", `{"model":"fusion-knowledge","messages":[{}],"stream":true}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(tc.body))
			if tc.authorization != "" {
				request.Header.Set("Authorization", tc.authorization)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.want || strings.Contains(response.Body.String(), "secret") {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
		})
	}
	if calls != 0 {
		t.Fatalf("resolver called %d times for rejected requests", calls)
	}
}

func TestHandlerRequiresExplicitChatCompletionsCapability(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(validCompletion)) }))
	defer upstream.Close()
	for _, tc := range []struct {
		name      string
		protocol  runnerv1.ModelProtocol
		supported []runnerv1.ModelProtocol
		want      int
	}{
		{"legacy chat", runnerv1.ModelProtocolOpenAIChatCompletions, nil, http.StatusOK},
		{"responses only", runnerv1.ModelProtocolOpenAIResponses, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, http.StatusServiceUnavailable},
		{"messages plus chat", runnerv1.ModelProtocolAnthropicMessages, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIChatCompletions}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := chatModel(upstream.URL + "/v1")
			model.Protocol, model.SupportedProtocols = tc.protocol, tc.supported
			handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return model, nil })})
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(`{"model":"fusion-knowledge","messages":[{}]}`))
			request.Header.Set("Authorization", "Bearer bridge-token")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestHandlerResolvesCurrentModelForEveryRequest(t *testing.T) {
	var resolved int
	var received int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		revision := string(rune('0' + received))
		if payload["model"] != "model-"+revision || r.Header.Get("Authorization") != "Bearer secret-"+revision {
			t.Error("upstream did not receive current model and credential")
		}
		_, _ = w.Write([]byte(validCompletion))
	}))
	defer upstream.Close()
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		resolved++
		model := chatModel(upstream.URL + "/v1")
		model.ModelID = "model-" + string(rune('0'+resolved))
		model.Secret = "secret-" + string(rune('0'+resolved))
		return model, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		request := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(`{"model":"fusion-knowledge","messages":[{}]}`))
		request.Header.Set("Authorization", "Bearer bridge-token")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("response=%d", response.Code)
		}
	}
	if resolved != 2 || received != 2 {
		t.Fatalf("resolutions=%d upstream calls=%d", resolved, received)
	}
}

func TestHandlerNormalizesRootGatewayURLToV1(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path=%q", request.URL.Path)
		}
		_, _ = w.Write([]byte(validCompletion))
	}))
	defer upstream.Close()
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil })})
	if err != nil {
		t.Fatal(err)
	}
	response := callBridge(handler, `{"model":"fusion-knowledge","messages":[{}]}`)
	if response.Code != http.StatusOK {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
}

func TestHandlerSanitizesRedirectProviderErrorsAndInvalidSuccessBodies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"redirect", http.StatusFound, ""},
		{"provider unauthorized", http.StatusUnauthorized, `{"error":{"message":"provider-secret"}}`},
		{"html success", http.StatusOK, "<html>provider-secret</html>"},
		{"error success", http.StatusOK, `{"error":{"message":"provider-secret"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()
			handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil })})
			if err != nil {
				t.Fatal(err)
			}
			response := callBridge(handler, `{"model":"fusion-knowledge","messages":[{}]}`)
			if response.Code != http.StatusBadGateway || strings.Contains(response.Body.String(), "secret") {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestHandlerDoesNotFollowUpstreamRedirect(t *testing.T) {
	redirected := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/redirected" {
			redirected++
			_, _ = w.Write([]byte(validCompletion))
			return
		}
		w.Header().Set("Location", "/redirected")
		w.WriteHeader(http.StatusFound)
	}))
	defer upstream.Close()
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil })})
	if err != nil {
		t.Fatal(err)
	}
	response := callBridge(handler, `{"model":"fusion-knowledge","messages":[{}]}`)
	if response.Code != http.StatusBadGateway || redirected != 0 {
		t.Fatalf("response=%d redirects=%d", response.Code, redirected)
	}
}

func TestHandlerEnforcesRequestAndResponseLimits(t *testing.T) {
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write([]byte(strings.Repeat("x", maxResponse+1)))
	}))
	defer upstream.Close()
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil })})
	if err != nil {
		t.Fatal(err)
	}
	tooLarge := `{"model":"fusion-knowledge","messages":[{"content":"` + strings.Repeat("x", maxRequest) + `"}]}`
	response := callBridge(handler, tooLarge)
	if response.Code != http.StatusBadRequest || calls != 0 {
		t.Fatalf("large request response=%d calls=%d", response.Code, calls)
	}
	response = callBridge(handler, `{"model":"fusion-knowledge","messages":[{}]}`)
	if response.Code != http.StatusBadGateway || calls != 1 {
		t.Fatalf("large response=%d calls=%d", response.Code, calls)
	}
}

func callBridge(handler http.Handler, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer bridge-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

const validCompletion = `{"id":"completion","choices":[{"message":{"role":"assistant","content":"ok"}}]}`

func TestHandlerSanitizesResolverAndUpstreamErrors(t *testing.T) {
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		return llmgateway.ResolvedModel{}, errors.New("provider secret leaked")
	})})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(`{"model":"fusion-knowledge","messages":[{}]}`))
	request.Header.Set("Authorization", "Bearer bridge-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "secret") {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
}

func chatModel(baseURL string) llmgateway.ResolvedModel {
	return llmgateway.ResolvedModel{CredentialSource: llmgateway.CredentialSourcePlatform, BaseURL: baseURL, ModelID: "provider-model", Secret: "platform-secret", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}}
}

func TestWrapperRetainsEmbeddingClientConfiguration(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("invalid chat configuration accepted")
	}
	original := &http.Client{}
	handler, err := New(Config{Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return llmgateway.ResolvedModel{}, nil }), Client: original})
	if err != nil {
		t.Fatal(err)
	}
	if original.Timeout != 0 || original.CheckRedirect != nil {
		t.Fatal("wrapper mutated caller client")
	}
	if handler.client.Timeout != requestTimeout {
		t.Fatal("embedding request lost bounded timeout")
	}
	request := httptest.NewRequest(http.MethodPost, "https://upstream.invalid", nil)
	if err = handler.client.CheckRedirect(request, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatal("embedding redirects accepted")
	}
}
