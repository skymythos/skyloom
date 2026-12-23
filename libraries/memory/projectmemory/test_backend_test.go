package projectmemory

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

type testConfig struct {
	Root string
	Now  func() time.Time
}

func newTestBackend(_ *testing.T, _ testConfig) (*StoreBackend, error) {
	var mu sync.Mutex
	return NewStoreBackend(memstore.New(), func(ctx context.Context, _ string, op func() error) error {
		mu.Lock()
		defer mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return op()
	})
}
