package knowledge_test

import (
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

func TestWorkspaceEmbeddingBindingPersistsAndMetadataUpdateCannotReplaceIt(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	base := knowledge.KnowledgeBase{ID: "frozen-index", OrganizationID: "organization", OwnerWorkspaceID: "workspace", Scope: knowledge.KnowledgeScopeWorkspace, Name: "Original", DraftBackendKBID: "draft", Status: knowledge.KnowledgeBaseActive, Revision: 1, CreatedBy: "user", CreatedAt: now, UpdatedAt: now, Embedding: &knowledge.WorkspaceEmbeddingBinding{WorkspaceID: "workspace", GatewayID: "embedding", Model: "vectors", ModelID: "vectors-v1", Dimension: 4, CredentialRevision: 3}}
	if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	base.Name, base.Embedding.ModelID, base.Embedding.CredentialRevision = "Renamed", "vectors-v2", 4
	if err := repository.UpdateKnowledgeBase(t.Context(), base, 1); err != nil {
		t.Fatal(err)
	}
	restarted, _ := knowledge.NewPostgresRepository(pool)
	stored, err := restarted.GetKnowledgeBase(t.Context(), base.ID)
	if err != nil || stored.Name != "Renamed" || stored.Embedding == nil || stored.Embedding.ModelID != "vectors-v1" || stored.Embedding.CredentialRevision != 3 {
		t.Fatalf("stored %#v %v", stored, err)
	}
	values, err := restarted.ListKnowledgeBases(t.Context())
	if err != nil || len(values) != 1 || values[0].Embedding.Dimension != 4 {
		t.Fatalf("listed %#v %v", values, err)
	}
	// 存量索引没有绑定，读取和普通元数据更新继续保留默认索引服务。
	base.ID, base.Embedding, base.Revision = "legacy-index", nil, 1
	if err := repository.CreateKnowledgeBase(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	stored, err = restarted.GetKnowledgeBase(t.Context(), base.ID)
	if err != nil || stored.Embedding != nil {
		t.Fatalf("legacy %#v %v", stored, err)
	}
}
