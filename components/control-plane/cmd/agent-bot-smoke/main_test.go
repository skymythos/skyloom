package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestSmokeSummaryNeverContainsSecretsOrModelText(t *testing.T) {
	payload, err := json.Marshal(smokeSummary{
		OK: true, GatewayID: "platform", GatewayRevision: 2, CredentialRevision: 3,
		LogicalModel: "coding", ModelCalls: 1, InputTokens: 4, OutputTokens: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"secret", "apiKey", "baseUrl", smokeSentinel} {
		if strings.Contains(string(payload), forbidden) {
			t.Fatalf("smoke summary contains forbidden value %q: %s", forbidden, payload)
		}
	}
}

func TestSmokeExpectedTextPreservesDefaultAndExpandsStreamProbe(t *testing.T) {
	if actual := smokeExpectedText(false); actual != smokeSentinel {
		t.Fatalf("默认 smoke 文本变更: %q", actual)
	}
	actual := smokeExpectedText(true)
	parts := strings.Split(actual, " ")
	if len(parts) != 12 {
		t.Fatalf("流式 smoke sentinel 数量 = %d, want 12", len(parts))
	}
	for _, part := range parts {
		if part != smokeSentinel {
			t.Fatalf("流式 smoke sentinel 不匹配: %q", part)
		}
	}
}

func TestSmokeSummaryReportsStreamDiagnosticsWithoutText(t *testing.T) {
	payload, err := json.Marshal(smokeSummary{OK: true, Stream: true, DeltaCount: 3})
	if err != nil {
		t.Fatal(err)
	}
	actual := string(payload)
	if !strings.Contains(actual, `"stream":true`) || !strings.Contains(actual, `"deltaCount":3`) {
		t.Fatalf("stream diagnostics missing: %s", actual)
	}
	if strings.Contains(actual, smokeSentinel) {
		t.Fatalf("summary leaked expected model text: %s", actual)
	}
}

func TestProbeGatewayStatusUsesResponsesContractWithoutExposingBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/responses" || request.Header.Get("Authorization") != "Bearer protected-secret" {
			t.Fatalf("request = %s, authorization present = %t", request.URL.Path, request.Header.Get("Authorization") != "")
		}
		writer.WriteHeader(http.StatusBadGateway)
		_, _ = writer.Write([]byte("sensitive provider response"))
	}))
	defer server.Close()
	status, err := probeGatewayStatus(context.Background(), modelconfig.FrozenModel{BaseURL: server.URL + "/v1", APIKey: "protected-secret", Model: "test-model"})
	if err != nil || status != http.StatusBadGateway {
		t.Fatalf("probeGatewayStatus() = %d, %v", status, err)
	}
}

func TestProbeGatewayCatalogOnlyReportsSelectedModelPresence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/models" || request.Header.Get("Authorization") != "Bearer protected-secret" {
			t.Fatalf("request = %s, authorization present = %t", request.URL.Path, request.Header.Get("Authorization") != "")
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":[{"id":"selected-model"},{"id":"private-model-name"}]}`))
	}))
	defer server.Close()
	status, present, err := probeGatewayCatalog(context.Background(), modelconfig.FrozenModel{BaseURL: server.URL, APIKey: "protected-secret", Model: "selected-model"})
	if err != nil || status != http.StatusOK || !present {
		t.Fatalf("probeGatewayCatalog() = %d, %t, %v", status, present, err)
	}
}

func TestGatewayEndpointNormalizesResponsesPath(t *testing.T) {
	tests := []struct {
		name     string
		baseURL  string
		expected string
	}{
		{name: "Gateway origin", baseURL: "https://gateway.example", expected: "https://gateway.example/v1/responses"},
		{name: "Gateway v1 root", baseURL: "https://gateway.example/v1/", expected: "https://gateway.example/v1/responses"},
		{name: "Gateway custom prefix", baseURL: "https://gateway.example/openai/v1", expected: "https://gateway.example/openai/v1/responses"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual, err := gatewayEndpoint(test.baseURL, "responses")
			if err != nil || actual != test.expected {
				t.Fatalf("gatewayEndpoint() = %q, %v; want %q", actual, err, test.expected)
			}
		})
	}
}
