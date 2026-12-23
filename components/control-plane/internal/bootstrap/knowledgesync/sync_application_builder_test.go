package knowledgesync

import (
	"bytes"
	"errors"
	"testing"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	gitconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/gitconnectortest"
)

func syncTestKeyProvider(t *testing.T) *llmgateway.AESKeyProvider {
	t.Helper()
	keys, err := llmgateway.NewAESKeyProvider("test", bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func TestKnowledgeSyncApplicationBuilderPreservesLiveIdentityAndKnowledgeTarget(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	registry := gitconnector.NewService(gitconnectortest.NewMemoryRepository(), syncTestKeyProvider(t))
	service, err := NewSyncService(SyncDeps{Identity: f.identities, Workspaces: f.identityRepository, KnowledgeBase: f.knowledge, Git: registry}, f.repository, f.tree)
	if err != nil {
		t.Fatal(err)
	}
	if service.wiki == nil || service.git == nil {
		t.Fatal("production assembly omitted GitHub Wiki reader")
	}
	f.service = service
	task := f.save(t, f.apiRequest())
	f.importDocument(t, knowledgeSyncImportRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, TaskID: task.ID, ExternalDocumentID: "assembled", Title: "Assembled", Content: "real target body"}, documentsync.ItemImported)
	if len(f.documents(t)) != 1 {
		t.Fatal("assembled service bypassed actual Knowledge target")
	}
	statuses, err := service.providerStatuses(t.Context(), iam.DefaultOrganizationID)
	if err != nil || len(statuses) != 0 {
		t.Fatalf("unconfigured providers=%+v err=%v", statuses, err)
	}
	revision, err := service.providerRevision(t.Context(), iam.DefaultOrganizationID, "feishu")
	if err != nil || revision != 0 {
		t.Fatalf("unconfigured revision=%d err=%v", revision, err)
	}
}

func TestKnowledgeSyncApplicationProviderPermissionUsesPersistedConfigAndSecret(t *testing.T) {
	t.Parallel()
	repository := enterpriseconnectortest.NewMemoryRepository()
	for _, provider := range []string{"feishu", "lark", "apigo"} {
		// Repository 的行类型保持私有；通过已声明的端口获取零值再保存，模拟已有配置。
		record, err := repository.GetProviderConfig(t.Context(), iam.DefaultOrganizationID, provider)
		if !errors.Is(err, enterpriseconnector.ErrNotFound) {
			t.Fatalf("fresh fixture provider=%s err=%v", provider, err)
		}
		record.Config = enterpriseconnector.ProviderConfig{OrganizationID: iam.DefaultOrganizationID, ID: provider, Name: provider, AppID: "test-app", ContentEnabled: true}
		record.Secret.Ciphertext, record.Secret.KeyVersion = "test-wrapped-secret", "test"
		if provider == "lark" {
			record.Secret.Ciphertext = ""
		}
		if _, err := repository.SaveProviderConfig(t.Context(), record, &record.Secret, 0); err != nil {
			t.Fatal(err)
		}
	}
	statuses, err := providerStatuses(repository)(t.Context(), iam.DefaultOrganizationID)
	if err != nil || len(statuses) != 3 {
		t.Fatalf("provider statuses=%+v err=%v", statuses, err)
	}
	for _, status := range statuses {
		if status.ContentGrantEnabled != (status.ID == "feishu") {
			t.Fatalf("document permission ignored provider config/capability: %+v", status)
		}
	}
	feishu, err := repository.GetProviderConfig(t.Context(), iam.DefaultOrganizationID, "feishu")
	if err != nil {
		t.Fatal(err)
	}
	feishu.Config.ContentEnabled = false
	if _, err = repository.SaveProviderConfig(t.Context(), feishu, nil, feishu.Config.Revision); err != nil {
		t.Fatal(err)
	}
	revision, err := providerRevision(repository)(t.Context(), iam.DefaultOrganizationID, "feishu")
	if err != nil || revision != 2 {
		t.Fatalf("current connector revision=%d err=%v", revision, err)
	}
	missing, err := providerRevision(repository)(t.Context(), iam.DefaultOrganizationID, "missing")
	if err != nil || missing != 0 {
		t.Fatalf("missing connector revision=%d err=%v", missing, err)
	}
	statuses, err = providerStatuses(repository)(t.Context(), iam.DefaultOrganizationID)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range statuses {
		if status.ContentGrantEnabled {
			t.Fatalf("provider disable failed to close document permission: %+v", status)
		}
	}
}
