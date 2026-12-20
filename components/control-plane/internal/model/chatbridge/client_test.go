package chatbridge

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
)

func TestPlatformChatClientCompleteAndCompat(t *testing.T) {
	var bodies []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"ok\":true}"}}]}`))
	}))
	defer upstream.Close()

	modelID := "gpt-5.4-mini"
	client, err := NewPlatformChatClient(resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		m := chatModel(upstream.URL + "/v1")
		m.ModelID = modelID
		return m, nil
	}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !client.Available(t.Context()) {
		t.Fatal("expected platform model available")
	}

	temp := 0.2
	maxTok := 256
	res, err := client.Complete(t.Context(), CompletionRequest{
		Messages:       []ChatMessage{{Role: "user", Content: "hello"}},
		Temperature:    &temp,
		MaxTokens:      &maxTok,
		ResponseFormat: map[string]any{"type": "json_object"},
	})
	if err != nil || res.ModelID != "gpt-5.4-mini" || !strings.Contains(res.Content, "ok") {
		t.Fatalf("unexpected result: %+v err=%v", res, err)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(bodies[0]), &sent); err != nil {
		t.Fatal(err)
	}
	if _, hasTemp := sent["temperature"]; hasTemp {
		t.Fatalf("expected temperature omitted for gpt-5+: %s", bodies[0])
	}
	if _, hasMaxCompletion := sent["max_completion_tokens"]; !hasMaxCompletion {
		t.Fatalf("expected max_completion_tokens for gpt-5+: %s", bodies[0])
	}

	modelID = "qwen3-coder-plus"
	_, err = client.Complete(t.Context(), CompletionRequest{
		Messages:    []ChatMessage{{Role: "user", Content: "hi"}},
		Temperature: &temp,
		MaxTokens:   &maxTok,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bodies[1], `"max_tokens":256`) || !strings.Contains(bodies[1], `"temperature":0.2`) {
		t.Fatalf("expected standard max_tokens and temperature for qwen: %s", bodies[1])
	}
}

func TestPlatformChatClientErrors(t *testing.T) {
	if _, err := NewPlatformChatClient(nil, nil, nil); err == nil {
		t.Fatal("expected error for nil resolver")
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error"}}`))
	}))
	defer upstream.Close()
	client, err := NewPlatformChatClient(resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		return chatModel(upstream.URL + "/v1"), nil
	}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Complete(t.Context(), CompletionRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}); !errors.Is(err, ErrUpstreamRejected) {
		t.Fatalf("expected ErrUpstreamRejected, got %v", err)
	}
	unavailable, _ := NewPlatformChatClient(resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		return llmgateway.ResolvedModel{}, errors.New("not configured")
	}), nil, nil)
	if unavailable.Available(t.Context()) {
		t.Fatal("expected unavailable")
	}
}
