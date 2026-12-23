package agentcli

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

// File 与 Configuration 沿用开发终端合同，内容由共用 Harness 实现生成。
type File = agentruntime.File
type Configuration = agentruntime.Configuration

// Adapter is the typed extension seam for a native CLI. Implementations are
// compiled into the image; this is intentionally not a dynamic plugin loader.
type Adapter interface {
	CLI() string
	Protocols() []string
	Configure(Entry) (Configuration, error)
}

type Registry struct {
	adapters map[string]Adapter
}

func NewRegistry(adapters ...Adapter) (*Registry, error) {
	registry := &Registry{adapters: make(map[string]Adapter, len(adapters))}
	for _, adapter := range adapters {
		if adapter == nil || !cliPattern.MatchString(adapter.CLI()) || len(adapter.Protocols()) == 0 {
			return nil, errors.New("invalid Agent CLI adapter")
		}
		if _, exists := registry.adapters[adapter.CLI()]; exists {
			return nil, fmt.Errorf("duplicate Agent CLI adapter %q", adapter.CLI())
		}
		registry.adapters[adapter.CLI()] = adapter
	}
	return registry, nil
}

func DefaultRegistry() *Registry {
	var adapters []Adapter
	for _, definition := range agentruntime.All() {
		adapters = append(adapters, nativeAdapter{definition.RuntimeID})
	}
	registry, err := NewRegistry(adapters...)
	if err != nil {
		panic(err)
	}
	return registry
}

func (registry *Registry) Adapter(cli string) (Adapter, bool) {
	if registry == nil {
		return nil, false
	}
	adapter, ok := registry.adapters[cli]
	return adapter, ok
}

func (registry *Registry) CLIs() []string {
	result := make([]string, 0, len(registry.adapters))
	for cli := range registry.adapters {
		result = append(result, cli)
	}
	sort.Strings(result)
	return result
}

// nativeAdapter 仅把开发终端 Entry 转为无生命周期的配置输入。
type nativeAdapter struct{ id string }

func (a nativeAdapter) CLI() string { return a.id }
func (a nativeAdapter) Protocols() []string {
	descriptor, _ := agentruntime.Lookup(a.id)
	return descriptor.ModelProtocols
}
func (a nativeAdapter) Configure(entry Entry) (Configuration, error) {
	return agentruntime.Configure(a.id, agentruntime.ModelConfiguration{
		ModelID: entry.ModelID, BaseURL: entry.BaseURL, Protocol: entry.Protocol, APIKeyEnv: entry.APIKeyEnv,
		ContextWindowTokens: entry.ContextWindowTokens, MaxOutputTokens: entry.MaxOutputTokens, InputModalities: slices.Clone(entry.InputModalities),
		Instructions: systemskills.CodeNavigationInstructions + "\n\n" + systemskills.CodeDeliveryInstructions,
	})
}
