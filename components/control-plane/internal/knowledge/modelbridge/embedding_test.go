package modelbridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type embeddingResolver struct {
	value llmgateway.ResolvedEmbedding
	id    string
	err   error
}

func (e *embeddingResolver) ResolveKnowledgeEmbedding(_ context.Context, id string) (llmgateway.ResolvedEmbedding, error) {
	e.id = id
	return e.value, e.err
}
func (e *embeddingResolver) ResolvePlatformAgentModel(context.Context) (llmgateway.ResolvedModel, error) {
	return llmgateway.ResolvedModel{}, e.err
}

func TestEmbeddingBridgeUsesFrozenWorkspaceCredentialAndValidatesDimensions(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer workspace-test" {
			t.Error("wrong endpoint or credential")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "frozen-model" {
			t.Error("model binding changed")
		}
		_, _ = w.Write([]byte(`{"model":"frozen-model","data":[{"index":0,"embedding":[1,2,3,4]}]}`))
	}))
	defer upstream.Close()
	models := &embeddingResolver{value: llmgateway.ResolvedEmbedding{ResolvedModel: llmgateway.ResolvedModel{BaseURL: upstream.URL + "/v1", ModelID: "frozen-model", Secret: "workspace-test", CredentialSource: llmgateway.CredentialSourceWorkspace, CredentialRevision: 3}, Dimension: 4}}
	handler, err := New(Config{Token: "bridge-test", Models: models, Embeddings: models})
	if err != nil {
		t.Fatal(err)
	}
	request := func(token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, EmbeddingPath, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	body := `{"model":"fusion-kb:kb_550e8400e29b41d4a716446655440000","input":["private text"]}`
	response := request("bridge-test", body)
	if response.Code != http.StatusOK || models.id != "550e8400-e29b-41d4-a716-446655440000" || strings.Contains(response.Body.String(), "workspace-test") {
		t.Fatalf("response %d %s", response.Code, response.Body.String())
	}
	if request("wrong", body).Code != http.StatusUnauthorized || calls != 1 {
		t.Fatal("unauthorized upstream call")
	}
	models.err = errors.New("revoked")
	if request("bridge-test", body).Code != http.StatusServiceUnavailable || calls != 1 {
		t.Fatal("revoked grant acquired")
	}
	models.err, models.value.Dimension = nil, 3
	if request("bridge-test", body).Code != http.StatusBadGateway {
		t.Fatal("dimension mismatch accepted")
	}
	if request("bridge-test", `{"model":"arbitrary","input":["text"]}`).Code != http.StatusBadRequest {
		t.Fatal("arbitrary model accepted")
	}
}

func TestEmbeddingBridgeRejectsUnknownSourceAndIncompleteAuthentication(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("invalid authentication reached provider") }))
	defer upstream.Close()
	for _, test := range []struct {
		name   string
		source llmgateway.CredentialSource
		key    string
		value  string
		status int
	}{
		{"unknown", llmgateway.CredentialSourceUnknown, "", "", http.StatusServiceUnavailable},
		{"user", llmgateway.CredentialSourceUser, "", "", http.StatusServiceUnavailable},
		{"missing value", llmgateway.CredentialSourcePlatform, "X-Token", "", http.StatusBadGateway},
		{"missing key", llmgateway.CredentialSourcePlatform, "", "value", http.StatusBadGateway},
		{"no authentication", llmgateway.CredentialSourcePlatform, "", "", http.StatusBadGateway},
	} {
		t.Run(test.name, func(t *testing.T) {
			models := &embeddingResolver{value: llmgateway.ResolvedEmbedding{ResolvedModel: llmgateway.ResolvedModel{BaseURL: upstream.URL, ModelID: "frozen-model", CredentialSource: test.source, CredentialRevision: 1}, Dimension: 4, AuthHeaderKey: test.key, AuthHeaderValue: test.value}}
			handler, err := New(Config{Token: "bridge-test", Models: models, Embeddings: models})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, EmbeddingPath, strings.NewReader(`{"model":"fusion-kb:kb_550e8400e29b41d4a716446655440000","input":["text"]}`))
			r.Header.Set("Authorization", "Bearer bridge-test")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Fatalf("status %d, want %d", w.Code, test.status)
			}
		})
	}
}

func TestEmbeddingBridgeChunksLargeInputBatchForStrictProviders(t *testing.T) {
	var batchSizes []int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		batchSizes = append(batchSizes, len(body.Input))
		if len(body.Input) > maxUpstreamEmbeddingBatch {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		vectors := make([]map[string]any, 0, len(body.Input))
		for i, text := range slices.Backward(body.Input) {
			vectors = append(vectors, map[string]any{"index": i, "embedding": []float64{float64(text[0]), 2, 3, 4}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "text-embedding-v4", "data": vectors})
	}))
	defer upstream.Close()

	models := &embeddingResolver{value: llmgateway.ResolvedEmbedding{
		ResolvedModel: llmgateway.ResolvedModel{BaseURL: upstream.URL + "/v1", ModelID: "text-embedding-v4", Secret: "kb-secret", CredentialSource: llmgateway.CredentialSourcePlatform, CredentialRevision: 1},
		Dimension:     4,
	}}
	handler, err := New(Config{Token: "bridge-test", Models: models, Embeddings: models})
	if err != nil {
		t.Fatal(err)
	}
	inputs := make([]string, 25)
	for i := range inputs {
		inputs[i] = string(rune('A' + i))
	}
	payload, _ := json.Marshal(map[string]any{"model": "fusion-kb:kb_550e8400e29b41d4a716446655440000", "input": inputs})
	req := httptest.NewRequest(http.MethodPost, EmbeddingPath, strings.NewReader(string(payload)))
	req.Header.Set("Authorization", "Bearer bridge-test")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if len(batchSizes) != 3 || batchSizes[0] != 10 || batchSizes[1] != 10 || batchSizes[2] != 5 {
		t.Fatalf("batchSizes=%v, want [10 10 5]", batchSizes)
	}
	var out embeddingResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Model != "fusion-kb:kb_550e8400e29b41d4a716446655440000" || len(out.Data) != 25 {
		t.Fatalf("unexpected response: model=%q len=%d", out.Model, len(out.Data))
	}
	for i, vector := range out.Data {
		if vector.Index != i || vector.Embedding[0] != float64('A'+i) {
			t.Fatalf("vector[%d] = %+v", i, vector)
		}
	}
}
