package integrations

import (
	"context"
	"errors"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
)

// trackerRequirementTestRegistry 创建只含内存仓储的 tracker 服务；需求来源目录只读取
// 定义，不触碰加密密钥，所以 keys 可以为 nil。
func trackerRequirementTestRegistry(t *testing.T) *trackerconnector.Registry {
	t.Helper()
	return trackerconnector.NewService(trackerconnectortest.NewMemoryRepository(), nil)
}

// saveTrackerConnector 以 system admin 身份写入一个部署级 tracker 定义。
func saveTrackerConnector(t *testing.T, registry *trackerconnector.Registry, connector trackerconnector.Connector) {
	t.Helper()
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	if _, err := registry.Save(admin, trackerconnector.SaveRequest{Connector: connector}); err != nil {
		t.Fatal(err)
	}
}

// newTrackerRequirementSources 在 registry 为 nil 时返回 nil 接口，让 identity handler
// 保持旧行为；否则只投影 enabled Connector 的 provider id，并按 id 去重。
func TestNewTrackerRequirementSourcesProjectsEnabledProviders(t *testing.T) {
	t.Parallel()
	if sources := NewTrackerRequirementSources(nil); sources != nil {
		t.Fatalf("nil registry produced %#v", sources)
	}
	registry := trackerRequirementTestRegistry(t)
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "member"})
	adapter := NewTrackerRequirementSources(registry)
	if providers, err := adapter.AvailableRequirementProviders(member); err != nil || len(providers) != 0 {
		t.Fatalf("empty registry = %#v, %v", providers, err)
	}
	saveTrackerConnector(t, registry, trackerconnector.Connector{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.app", Enabled: true})
	saveTrackerConnector(t, registry, trackerconnector.Connector{ID: "linear-backup", Name: "Linear backup", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.example", Enabled: true})
	if providers, err := adapter.AvailableRequirementProviders(member); err != nil || len(providers) != 1 || providers[0] != "linear" {
		t.Fatalf("providers = %#v, %v", providers, err)
	}
	if _, err := adapter.AvailableRequirementProviders(context.Background()); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("unauthenticated adapter error = %v", err)
	}
}

// 禁用 Connector 不进入需求来源列表；目录读取失败把错误交给 identity handler 降级，
// 由上层决定是否记录日志而不是返回 500。
func TestTrackerRequirementSourcesSkipsDisabledConnectors(t *testing.T) {
	t.Parallel()
	registry := trackerRequirementTestRegistry(t)
	saveTrackerConnector(t, registry, trackerconnector.Connector{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, BaseURL: "https://linear.app", Enabled: false})
	adapter := NewTrackerRequirementSources(registry)
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "member"})
	if providers, err := adapter.AvailableRequirementProviders(member); err != nil || len(providers) != 0 {
		t.Fatalf("providers = %#v, %v", providers, err)
	}
}
