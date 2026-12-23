package application

import (
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

func TestLifecycleRecoversBackgroundPanicAndCompletesClose(t *testing.T) {
	life := newLifecycle()
	ranNormal := make(chan struct{})

	life.Go("panic-fire-and-forget", func() {
		panic("boom")
	})
	life.GoAndWait("panic-waited", func() {
		panic("waited boom")
	})
	life.GoAndWait("normal-waited", func() {
		close(ranNormal)
	})

	<-ranNormal
	life.Close()

	var wg sync.WaitGroup
	ranGroup := false
	safego.Go(&wg, "wg-panic", func() {
		panic("wg boom")
	})
	safego.Go(&wg, "wg-normal", func() {
		ranGroup = true
	})
	wg.Wait()
	if !ranGroup {
		t.Fatal("expected goRecover normal callback to execute")
	}
}
