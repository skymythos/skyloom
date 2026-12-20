package llmgateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

type embeddingCredentialBarrier struct {
	*FileRepository
	entered     chan struct{}
	release     chan struct{}
	intercepted atomic.Bool
}

func (r *embeddingCredentialBarrier) GetPlatformCredential(ctx context.Context, id string, revision uint64) (encryptedPlatformCredential, error) {
	if r.intercepted.CompareAndSwap(false, true) {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return encryptedPlatformCredential{}, ctx.Err()
		}
	}
	return r.FileRepository.GetPlatformCredential(ctx, id, revision)
}

// 固定 Gateway A 快照后原子切换 B+KeyB，三个调用入口都不能把 KeyB 带回 A。
func TestEmbeddingConcurrentEndpointChangeNeverSendsNewCredentialToOldTarget(t *testing.T) {
	for _, operation := range []string{"discover", "probe", "resolve"} {
		t.Run(operation, func(t *testing.T) { testEmbeddingEndpointSnapshot(t, operation) })
	}
}
func testEmbeddingEndpointSnapshot(t *testing.T, operation string) {
	t.Helper()
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	var oldCalls atomic.Int32
	oldTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		oldCalls.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2,3]}]}`))
	}))
	defer oldTarget.Close()
	newTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "new-target-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2,3]}]}`))
	}))
	defer newTarget.Close()
	gateway, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt(oldTarget.URL)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "old-target-secret"}); err != nil {
		t.Fatal(err)
	}
	barrier := &embeddingCredentialBarrier{FileRepository: registry.repository.(*FileRepository), entered: make(chan struct{}), release: make(chan struct{})}
	registry.repository = barrier
	result := make(chan error, 1)
	go func() { result <- embeddingSnapshotOperation(ctx, registry, operation, gateway) }()
	<-barrier.entered
	changed := gateway
	changed.BaseURL = newTarget.URL
	input := EmbeddingCredentialInput{HeaderKey: "X-Key", HeaderValue: "new-target-secret", ExpectedRevision: 1}
	_, err = registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: changed, ExpectedRevision: gateway.Revision, Credential: &input})
	close(barrier.release)
	if err != nil {
		t.Fatal(err)
	}
	if callErr := <-result; !errors.Is(callErr, ErrSecretUnavailable) {
		t.Fatalf("stale endpoint snapshot error: %v", callErr)
	}
	if oldCalls.Load() != 0 {
		t.Fatal("concurrent credential change sent a request to the old target")
	}
}
func embeddingSnapshotOperation(ctx context.Context, registry *Registry, operation string, gateway Gateway) error {
	switch operation {
	case "discover":
		_, err := registry.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{GatewayID: gateway.ID, BaseURL: gateway.BaseURL})
		return err
	case "probe":
		_, err := registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{GatewayID: gateway.ID, BaseURL: gateway.BaseURL, ModelID: "vendor/embed"})
		return err
	default:
		_, err := registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: gateway.ID, Model: "vendor/embed"}, 0)
		return err
	}
}
