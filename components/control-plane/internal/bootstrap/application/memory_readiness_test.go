package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

type failingHealthStore struct {
	store.Store
	err error
}

func (s failingHealthStore) Health(context.Context) error { return s.err }

func TestMemoryRuntimeEnabledParsing(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		want    bool
		wantErr bool
	}{
		{raw: "", want: true},
		{raw: "true", want: true},
		{raw: "false", want: false},
		{raw: "yes", wantErr: true},
		{raw: "1", wantErr: true},
	} {
		t.Setenv("FUSION_MEMORY_ENABLED", tc.raw)
		got, err := memoryRuntimeEnabled()
		if (err != nil) != tc.wantErr {
			t.Fatalf("FUSION_MEMORY_ENABLED=%q err=%v wantErr=%v", tc.raw, err, tc.wantErr)
		}
		if err == nil && got != tc.want {
			t.Fatalf("FUSION_MEMORY_ENABLED=%q got=%v want=%v", tc.raw, got, tc.want)
		}
	}
}

func TestMemoryReadinessProbesStoreWhenEnabled(t *testing.T) {
	okPrimary := readinessCheck(func(context.Context) error { return nil })
	disabled := memoryReadiness{primary: okPrimary, enabled: false}
	if err := disabled.Ready(t.Context()); err != nil {
		t.Fatalf("disabled readiness failed: %v", err)
	}
	missingStore := memoryReadiness{primary: okPrimary, enabled: true}
	if err := missingStore.Ready(t.Context()); err == nil {
		t.Fatal("expected missing store to fail readiness")
	}
	unhealthy := memoryReadiness{primary: okPrimary, enabled: true, store: failingHealthStore{Store: memstore.New(), err: errors.New("pg down")}}
	if err := unhealthy.Ready(t.Context()); err == nil {
		t.Fatal("expected unhealthy store to fail readiness")
	}
	healthy := memoryReadiness{primary: okPrimary, enabled: true, store: memstore.New()}
	if err := healthy.Ready(t.Context()); err != nil {
		t.Fatalf("expected healthy memstore to pass readiness, got %v", err)
	}
}
