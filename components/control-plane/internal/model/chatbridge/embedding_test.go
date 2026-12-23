package chatbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type embeddingResolverFunc func(context.Context) (llmgateway.ResolvedEmbedding, error)

func (f embeddingResolverFunc) ResolveCurrentPlatformEmbedding(ctx context.Context) (llmgateway.ResolvedEmbedding, error) {
	return f(ctx)
}

func TestHandlerProxiesPlatformEmbeddingsAndRotatesCredentials(t *testing.T) {
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/v1/embeddings" {
			t.Fatalf("unexpected upstream %s %s", r.Method, r.URL.Path)
		}
		wantHeader := "Api-Key-" + string(rune('0'+calls))
		if r.Header.Get("X-Api-Key") != wantHeader {
			t.Fatalf("auth header=%q, want %q", r.Header.Get("X-Api-Key"), wantHeader)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["model"] != "BAAI/bge-m3" || payload["encoding_format"] != "float" {
			t.Fatalf("unexpected upstream payload: %s", string(raw))
		}
		if _, hasDimensions := payload["dimensions"]; hasDimensions {
			t.Fatalf("openai-specific dimensions leaked to upstream: %s", string(raw))
		}
		inputs := payload["input"].([]any)
		vectors := make([]map[string]any, len(inputs))
		for i := range inputs {
			vectors[i] = map[string]any{"index": i, "embedding": []float64{0.1, 0.2, 0.3, 0.4}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": vectors, "usage": map[string]int{"prompt_tokens": 3, "total_tokens": 3}})
	}))
	defer upstream.Close()

	var boundModel string
	var boundDims int
	handler, err := New(Config{
		Path:                Path,
		ModelAlias:          ModelAlias,
		HealthPath:          "/health",
		ModelInfoPath:       "/model",
		EmbeddingPath:       "/v1/embeddings",
		EmbeddingAlias:      "fusion-memory-embedding",
		EmbeddingDimensions: 4,
		Token:               "bridge-token",
		Models:              resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil }),
		Embeddings: embeddingResolverFunc(func(context.Context) (llmgateway.ResolvedEmbedding, error) {
			next := string(rune('0' + calls + 1))
			return llmgateway.ResolvedEmbedding{
				ResolvedModel: llmgateway.ResolvedModel{
					CredentialSource: llmgateway.CredentialSourcePlatform,
					BaseURL:          upstream.URL,
					ModelID:          "BAAI/bge-m3",
				},
				AuthHeaderKey:   "X-Api-Key",
				AuthHeaderValue: "Api-Key-" + next,
				Dimension:       4,
			}, nil
		}),
		BindEmbedding: func(_ context.Context, modelID string, dims int) error {
			if boundModel != "" && (boundModel != modelID || boundDims != dims) {
				return ErrEmbeddingConflict
			}
			boundModel, boundDims = modelID, dims
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{
		`{"model":"fusion-memory-embedding","input":"single text","dimensions":4,"encoding_format":"float"}`,
		`{"model":"fusion-memory-embedding","input":["first","second"]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer bridge-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out embeddingWireResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Object != "list" || out.Model != "fusion-memory-embedding" || out.Usage.TotalTokens != 3 {
			t.Fatalf("unexpected response: %+v", out)
		}
	}
	if calls != 2 || boundModel != "BAAI/bge-m3" || boundDims != 4 {
		t.Fatalf("calls=%d bound=%s/%d", calls, boundModel, boundDims)
	}
}

func TestHandlerEmbeddingRejectsInvalidDriftAndMalformedUpstream(t *testing.T) {
	currentModel := "BAAI/bge-m3"
	currentDims := 4
	upstreamBody := `{"data":[{"index":0,"embedding":[0.1,0.2,0.3,0.4]}]}`
	upstreamStatus := http.StatusOK
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(upstreamStatus)
		_, _ = w.Write([]byte(upstreamBody))
	}))
	defer upstream.Close()

	var frozen string
	handler, err := New(Config{
		Path:                Path,
		ModelAlias:          ModelAlias,
		EmbeddingPath:       "/v1/embeddings",
		EmbeddingAlias:      "fusion-memory-embedding",
		EmbeddingDimensions: 4,
		Token:               "bridge-token",
		Models:              resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil }),
		Embeddings: embeddingResolverFunc(func(context.Context) (llmgateway.ResolvedEmbedding, error) {
			if currentModel == "" {
				return llmgateway.ResolvedEmbedding{}, errors.New("missing")
			}
			return llmgateway.ResolvedEmbedding{
				ResolvedModel: llmgateway.ResolvedModel{
					CredentialSource: llmgateway.CredentialSourcePlatform,
					BaseURL:          upstream.URL + "/v1",
					ModelID:          currentModel,
					Secret:           "bearer-secret",
				},
				Dimension: currentDims,
			}, nil
		}),
		BindEmbedding: func(_ context.Context, modelID string, _ int) error {
			if frozen == "" {
				frozen = modelID
				return nil
			}
			if frozen != modelID {
				return ErrEmbeddingConflict
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	call := func(auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := call("", `{"model":"fusion-memory-embedding","input":"hi"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth=%d", rec.Code)
	}
	for _, bad := range []string{
		`{"model":"wrong","input":"hi"}`,
		`{"model":"fusion-memory-embedding","input":"hi","dimensions":8}`,
		`{"model":"fusion-memory-embedding","input":"hi","encoding_format":"base64"}`,
		`{"model":"fusion-memory-embedding","input":[]}`,
		`{"model":"fusion-memory-embedding","input":"hi","unknown":1}`,
	} {
		if rec := call("Bearer bridge-token", bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad body %s -> %d", bad, rec.Code)
		}
	}

	if rec := call("Bearer bridge-token", `{"model":"fusion-memory-embedding","input":"ok"}`); rec.Code != http.StatusOK {
		t.Fatalf("initial bind=%d %s", rec.Code, rec.Body.String())
	}

	currentModel = "text-embedding-3-small"
	if rec := call("Bearer bridge-token", `{"model":"fusion-memory-embedding","input":"drift"}`); rec.Code != http.StatusConflict {
		t.Fatalf("model drift=%d %s", rec.Code, rec.Body.String())
	}

	currentModel = "BAAI/bge-m3"
	currentDims = 8
	if rec := call("Bearer bridge-token", `{"model":"fusion-memory-embedding","input":"dim-mismatch"}`); rec.Code != http.StatusConflict {
		t.Fatalf("dim mismatch=%d", rec.Code)
	}

	currentDims = 4
	upstreamBody = `{"data":[{"index":0,"embedding":[0.1,0.2]}]}`
	if rec := call("Bearer bridge-token", `{"model":"fusion-memory-embedding","input":"short-vector"}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("short vector=%d", rec.Code)
	}

	currentModel = ""
	if rec := call("Bearer bridge-token", `{"model":"fusion-memory-embedding","input":"unconfigured"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured=%d", rec.Code)
	}
}

func TestHandlerSplitsLargeEmbeddingBatchIntoProviderChunks(t *testing.T) {
	var batchSizes []int
	failSecond := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload struct {
			Input []string `json:"input"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		batchSizes = append(batchSizes, len(payload.Input))
		if len(payload.Input) > maxUpstreamEmbeddingBatch {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if failSecond && len(batchSizes) == 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		vectors := make([]map[string]any, 0, len(payload.Input))
		for i, text := range slices.Backward(payload.Input) {
			var seq float64
			for _, ch := range text {
				seq += float64(ch)
			}
			vectors = append(vectors, map[string]any{"index": i, "embedding": []float64{seq, float64(len(text)), 0, 1}})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": vectors, "usage": map[string]int{"prompt_tokens": len(payload.Input), "total_tokens": len(payload.Input)}})
	}))
	defer upstream.Close()

	handler, err := New(Config{
		Path:                Path,
		ModelAlias:          ModelAlias,
		EmbeddingPath:       "/v1/embeddings",
		EmbeddingAlias:      "fusion-memory-embedding",
		EmbeddingDimensions: 4,
		Token:               "bridge-token",
		Models:              resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil }),
		Embeddings: embeddingResolverFunc(func(context.Context) (llmgateway.ResolvedEmbedding, error) {
			return llmgateway.ResolvedEmbedding{
				ResolvedModel: llmgateway.ResolvedModel{CredentialSource: llmgateway.CredentialSourcePlatform, BaseURL: upstream.URL + "/v1", ModelID: "text-embedding-v4", Secret: "secret"},
				Dimension:     4,
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	inputs := make([]string, 23)
	for i := range inputs {
		inputs[i] = strings.Repeat(string(rune('a'+i)), 2)
	}
	body, _ := json.Marshal(map[string]any{"model": "fusion-memory-embedding", "input": inputs})

	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer bridge-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(batchSizes) != 3 || batchSizes[0] != 10 || batchSizes[1] != 10 || batchSizes[2] != 3 {
		t.Fatalf("batchSizes=%v, want [10 10 3]", batchSizes)
	}
	var out embeddingWireResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 23 || out.Usage.TotalTokens != 23 {
		t.Fatalf("unexpected response len=%d usage=%+v", len(out.Data), out.Usage)
	}
	for i, item := range out.Data {
		wantFirst := float64(rune('a'+i)) * 2
		if item.Index != i || item.Embedding[0] != wantFirst {
			t.Fatalf("index %d got idx=%d vec=%v", i, item.Index, item.Embedding)
		}
	}

	batchSizes = nil
	failSecond = true
	req = httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer bridge-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("partial batch failure status=%d, want 502", rec.Code)
	}
}
