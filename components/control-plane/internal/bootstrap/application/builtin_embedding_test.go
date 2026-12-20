package application

import (
	"context"
	"errors"
	"testing"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type builtinEmbeddingRecorder struct {
	config llmgateway.BuiltinEmbeddingConfig
	called bool
	err    error
}

func (r *builtinEmbeddingRecorder) BootstrapBuiltinEmbedding(_ context.Context, config llmgateway.BuiltinEmbeddingConfig) (bool, error) {
	r.called, r.config = true, config
	return r.err == nil, r.err
}

func TestBuiltinEmbeddingStartupDisabledWithoutDeploymentConfiguration(t *testing.T) {
	t.Parallel()
	created, err := bootstrapBuiltinEmbeddingFromEnvironment(t.Context(), nil, func(string) string { return "" })
	if created || err != nil {
		t.Fatalf("disabled bootstrap: created=%v err=%v", created, err)
	}
}

func TestBuiltinEmbeddingStartupForwardsDeploymentSecretAndErrors(t *testing.T) {
	t.Parallel()
	values := map[string]string{"FUSION_BUILTIN_EMBEDDING_BASE_URL": " http://fusion-embedding-runtime.fusion.svc:8080/v1 ", "FUSION_BUILTIN_EMBEDDING_API_KEY": " fixture-only "}
	failure := errors.New("bootstrap unavailable")
	for _, wantErr := range []error{nil, failure} {
		recorder := &builtinEmbeddingRecorder{err: wantErr}
		created, err := bootstrapBuiltinEmbeddingFromEnvironment(t.Context(), recorder, func(key string) string { return values[key] })
		if !recorder.called || recorder.config.BaseURL != "http://fusion-embedding-runtime.fusion.svc:8080/v1" || recorder.config.APIKey != "fixture-only" || !errors.Is(err, wantErr) || created != (wantErr == nil) {
			t.Fatal("startup configuration or error propagation mismatch")
		}
	}
}
