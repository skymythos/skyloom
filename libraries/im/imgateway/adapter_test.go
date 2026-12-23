package imgateway

import (
	"errors"
	"testing"
)

func TestIsLarkProvider(t *testing.T) {
	for provider, want := range map[string]bool{"lark": true, "feishu": true, "slack": false, "": false, "Lark": false, "feishu ": false} {
		if got := IsLarkProvider(provider); got != want {
			t.Errorf("provider=%q got=%v want=%v", provider, got, want)
		}
	}
}

func TestRegistrySelectsOnlyRegisteredProvider(t *testing.T) {
	var received AdapterConfig
	unavailable := errors.New("configured provider unavailable")
	registry, err := NewRegistry(Provider{ID: "test", Capabilities: Capabilities{Threads: true}, Open: func(config AdapterConfig) (Adapter, error) { received = config; return nil, unavailable }})
	if err != nil {
		t.Fatal(err)
	}
	config := AdapterConfig{Provider: "test", TenantID: "tenant-a", AppID: "app-a"}
	if _, err := registry.Open(config); !errors.Is(err, unavailable) || received.TenantID != "tenant-a" || received.AppID != "app-a" {
		t.Fatalf("wrong factory/config: %#v, %v", received, err)
	}
	received = AdapterConfig{}
	if _, err := registry.Open(AdapterConfig{Provider: "other"}); !errors.Is(err, ErrNotFound) || received.Provider != "" {
		t.Fatalf("unknown provider reached factory: %#v %v", received, err)
	}
	caps, ok := registry.Capabilities("test")
	if !ok || !caps.Threads || caps.Streaming {
		t.Fatalf("capabilities invented: %#v %v", caps, ok)
	}
	if _, ok := registry.Capabilities("other"); ok {
		t.Fatal("unknown provider has capabilities")
	}
}
func TestRegistryRejectsDuplicateOrIncompleteProvider(t *testing.T) {
	p := Provider{ID: "test", Open: func(AdapterConfig) (Adapter, error) { return nil, nil }}
	if _, err := NewRegistry(p, p); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	for _, p := range []Provider{{}, {ID: "test"}, {Open: p.Open}} {
		if _, err := NewRegistry(p); !errors.Is(err, ErrInvalid) {
			t.Fatalf("incomplete: %v", err)
		}
	}
}
