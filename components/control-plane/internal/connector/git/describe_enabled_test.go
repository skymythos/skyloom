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

// failingRepository 让 GetConnector 返回仓储错误，用于断言错误会向上传播。
type failingRepository struct{ gitconnector.Repository }

func (failingRepository) GetConnector(context.Context, string) (gitconnector.Connector, error) {
	return gitconnector.Connector{}, errors.New("repository is unavailable")
}

// DescribeEnabled 是 Connector 事件入口在验签前解析 provider 的只读端口：
// 它不要求 principal（入口用派生密钥鉴权），只返回 provider 与启用状态。
func TestDescribeEnabledReportsProviderAndState(t *testing.T) {
	repository := gitconnectortest.NewMemoryRepository()
	keys, err := llmgateway.NewAESKeyProvider("test-v1", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	registry := gitconnector.NewService(repository, keys)
	admin := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	for _, connector := range []gitconnector.Connector{
		{ID: "github-com", Name: "GitHub", Provider: gitconnector.ProviderGitHub, BaseURL: "https://github.com", Enabled: true},
		{ID: "gitlab-com", Name: "GitLab.com", Provider: gitconnector.ProviderGitLab, BaseURL: "https://gitlab.com", Enabled: false},
	} {
		if _, err := registry.Save(admin, gitconnector.SaveRequest{Connector: connector}); err != nil {
			t.Fatal(connector.ID, err)
		}
	}
	for _, tc := range []struct {
		id       string
		provider gitconnector.Provider
		enabled  bool
	}{
		{"github-com", gitconnector.ProviderGitHub, true},
		{"gitlab-com", gitconnector.ProviderGitLab, false},
		{"unknown", "", false},
		{"Invalid ID", "", false},
		{"", "", false},
	} {
		provider, enabled, err := registry.DescribeEnabled(context.Background(), tc.id)
		if err != nil || provider != tc.provider || enabled != tc.enabled {
			t.Fatalf("DescribeEnabled(%q) = (%q, %v, %v)", tc.id, provider, enabled, err)
		}
	}
	if _, _, err := (gitconnector.NewService(failingRepository{repository}, keys)).DescribeEnabled(context.Background(), "github-com"); err == nil {
		t.Fatal("a repository error was swallowed")
	}
	var missing *gitconnector.Registry
	if provider, enabled, err := missing.DescribeEnabled(context.Background(), "github-com"); err != nil || provider != "" || enabled {
		t.Fatalf("nil registry = (%q, %v, %v)", provider, enabled, err)
	}
}
