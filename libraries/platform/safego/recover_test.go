package safego

import (
	"sync"
	"testing"
)

func TestRunAndGoRecoverPanics(t *testing.T) {
	Run("panic-sync", func() {
		panic("sync boom")
	})

	var wg sync.WaitGroup
	ranNormal := false
	Go(&wg, "panic-async", func() {
		panic("async boom")
	})
	Go(&wg, "normal-async", func() {
		ranNormal = true
	})
	wg.Wait()
	if !ranNormal {
		t.Fatal("expected normal task to complete alongside recovered panic task")
	}
}
