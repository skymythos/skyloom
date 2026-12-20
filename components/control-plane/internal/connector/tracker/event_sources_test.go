package trackerconnector_test

import (
	"context"
	"errors"
	"testing"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	trackerconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/trackerconnectortest"
)

type failingEventSourceRepository struct {
	trackerconnector.Repository
	err error
}

func (r failingEventSourceRepository) ListConnectors(context.Context) ([]trackerconnector.Connector, error) {
	return nil, r.err
}

func TestListEventSourcesDoesNotHideRepositoryFailures(t *testing.T) {
	var absent *trackerconnector.Registry
	if sources, err := absent.ListEventSources(t.Context()); sources != nil || err != nil {
		t.Fatalf("absent directory: sources = %#v, err = %v", sources, err)
	}
	failure := errors.New("directory unavailable")
	registry := trackerconnector.NewService(failingEventSourceRepository{err: failure}, nil)
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "member"})
	if _, err := registry.ListEventSources(ctx); !errors.Is(err, failure) {
		t.Fatalf("repository failure = %v", err)
	}
}

// TestListEventSourcesIncludesDisabledForMembers 覆盖事件选择器的 tracker 目录投影：
// 登录成员能看到禁用的 Connector，结果按 ID 排序，且只暴露安全字段。
func TestListEventSourcesIncludesDisabledForMembers(t *testing.T) {
	registry := trackerconnector.NewService(trackerconnectortest.NewMemoryRepository(), nil)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	for _, connector := range []trackerconnector.Connector{
		{ID: "jira", Name: "Jira", Provider: trackerconnector.ProviderJira, BaseURL: "https://acme.atlassian.net", Enabled: true},
		{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, Enabled: false},
	} {
		if _, err := registry.Save(admin, trackerconnector.SaveRequest{Connector: connector}); err != nil {
			t.Fatal(connector.ID, err)
		}
	}
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "member"})
	sources, err := registry.ListEventSources(member)
	if err != nil {
		t.Fatal(err)
	}
	want := []trackerconnector.EventSource{
		{ID: "jira", Name: "Jira", Provider: trackerconnector.ProviderJira, Enabled: true},
		{ID: "linear", Name: "Linear", Provider: trackerconnector.ProviderLinear, Enabled: false},
	}
	if len(sources) != len(want) {
		t.Fatalf("sources = %#v", sources)
	}
	for i := range want {
		if sources[i] != want[i] {
			t.Fatalf("sources[%d] = %#v, want %#v", i, sources[i], want[i])
		}
	}
	if _, err = registry.ListEventSources(context.Background()); !errors.Is(err, trackerconnector.ErrForbidden) {
		t.Fatalf("unauthenticated err = %v", err)
	}
}
