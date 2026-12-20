package taskruntime

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestConfigurationCacheCoalescesRefreshAndCancelsWaiter(t *testing.T) {
	cache := newChatConfigurationCache()
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := cache.read(t.Context(), "scope", "version", true, func() (chatConfiguration, error) {
			close(started)
			<-release
			return chatConfiguration{}, nil
		})
		finished <- err
	}()
	<-started
	read, err := cache.begin("scope", "version", true)
	if err != nil || read.owner || read.pending == nil {
		t.Fatal("refresh not coalesced", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = awaitConfiguration(ctx, read.pending); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = cache.read(ctx, "scope", "version", true, func() (chatConfiguration, error) { t.Error("duplicate refresh"); return chatConfiguration{}, nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
	if _, err = awaitConfiguration(t.Context(), read.pending); err != nil {
		t.Fatal(err)
	}
	if _, err = cache.read(t.Context(), "scope", "version", false, func() (chatConfiguration, error) { t.Error("unexpected rediscovery"); return chatConfiguration{}, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestConfigurationCacheOldDiscoveryCannotOverwriteNewVersion(t *testing.T) {
	cache := newChatConfigurationCache()
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := cache.read(t.Context(), "scope", "old", false, func() (chatConfiguration, error) { close(started); <-release; return chatConfiguration{}, nil })
		finished <- err
	}()
	<-started
	if _, err := cache.read(t.Context(), "scope", "new", false, func() (chatConfiguration, error) { return chatConfiguration{}, nil }); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if _, err := cache.read(t.Context(), "scope", "new", false, func() (chatConfiguration, error) {
		t.Error("old version overwrote new")
		return chatConfiguration{}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestConfigurationCacheEvictsIdleAndEnforcesCapacity(t *testing.T) {
	cache := newChatConfigurationCache()
	for i := range 128 {
		_, err := cache.begin(fmt.Sprint(i), "v1", false)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cache.begin("overflow", "v1", false); err == nil {
		t.Fatal("unbounded scopes")
	}
	cache.entries["0"].pending = nil
	cache.entries["0"].used = time.Now().Add(-time.Minute)
	if _, err := cache.begin("replacement", "v1", false); err != nil {
		t.Fatal(err)
	}
	if _, exists := cache.entries["0"]; exists {
		t.Fatal("oldest not evicted")
	}
	cache.entries["replacement"].pending = nil
	cache.entries["replacement"].used = time.Now().Add(-time.Hour)
	cache.evict(time.Now())
	if _, exists := cache.entries["replacement"]; exists {
		t.Fatal("idle scope retained")
	}
}

func TestConfigurationCacheFailedRefreshPreservesLastSnapshot(t *testing.T) {
	cache := newChatConfigurationCache()
	_, err := cache.read(t.Context(), "scope", "v1", false, func() (chatConfiguration, error) {
		return chatConfiguration{Runtimes: []chatRuntimeOption{{RequiresTokenCapacities: true}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = cache.read(t.Context(), "scope", "v1", true, func() (chatConfiguration, error) {
		return chatConfiguration{}, context.DeadlineExceeded
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("request failure was hidden", err)
	}
	retained, err := cache.read(t.Context(), "scope", "v1", false, func() (chatConfiguration, error) {
		t.Fatal("failed refresh destroyed last snapshot")
		return chatConfiguration{}, nil
	})
	if err != nil || len(retained.Runtimes) != 1 || !retained.Runtimes[0].RequiresTokenCapacities {
		t.Fatal("last snapshot was not retained", retained, err)
	}
}

func TestConfigurationCacheDoesNotCacheCanceledDiscovery(t *testing.T) {
	cache := newChatConfigurationCache()
	_, err := cache.read(t.Context(), "scope", "v1", false, func() (chatConfiguration, error) { return chatConfiguration{}, context.Canceled })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	called := false
	_, err = cache.read(t.Context(), "scope", "v1", false, func() (chatConfiguration, error) { called = true; return chatConfiguration{}, nil })
	if err != nil || !called {
		t.Fatal("failed discovery cached", err)
	}
}
