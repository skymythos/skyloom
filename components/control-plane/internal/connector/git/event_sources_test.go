package gitconnector_test

import (
	"context"
	"errors"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

type failingEventSourceRepository struct {
	gitconnector.Repository
	err error
}

func (r failingEventSourceRepository) ListConnectors(context.Context) ([]gitconnector.Connector, error) {
	return nil, r.err
}

func TestListEventSourcesDoesNotHideRepositoryFailures(t *testing.T) {
	var absent *gitconnector.Registry
	if sources, err := absent.ListEventSources(t.Context()); sources != nil || err != nil {
		t.Fatalf("absent directory: sources = %#v, err = %v", sources, err)
	}
	failure := errors.New("directory unavailable")
	registry := gitconnector.NewService(failingEventSourceRepository{err: failure}, nil)
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "member"})
	if _, err := registry.ListEventSources(ctx); !errors.Is(err, failure) {
		t.Fatalf("repository failure = %v", err)
	}
}

// TestListEventSourcesIncludesDisabledForMembers 覆盖事件选择器的目录投影：
// 登录成员能看到禁用的 Connector，结果按 ID 排序，且只暴露安全字段。
func TestListEventSourcesIncludesDisabledForMembers(t *testing.T) {
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	for _, connector := range []gitconnector.Connector{
		{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true},
		{ID: "gitlab-com", Name: "GitLab.com", Provider: gitconnector.ProviderGitLab, BaseURL: "https://gitlab.com", Enabled: false},
	} {
		if _, err := registry.Save(admin, gitconnector.SaveRequest{Connector: connector}); err != nil {
			t.Fatal(connector.ID, err)
		}
	}
	member := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "member"})
	sources, err := registry.ListEventSources(member)
	if err != nil {
		t.Fatal(err)
	}
	want := []gitconnector.EventSource{
		{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, Enabled: true},
		{ID: "gitlab-com", Name: "GitLab.com", Provider: gitconnector.ProviderGitLab, Enabled: false},
	}
	if len(sources) != len(want) {
		t.Fatalf("sources = %#v", sources)
	}
	for i := range want {
		if sources[i] != want[i] {
			t.Fatalf("sources[%d] = %#v, want %#v", i, sources[i], want[i])
		}
	}
	if _, err = registry.ListEventSources(context.Background()); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatalf("unauthenticated err = %v", err)
	}
}
