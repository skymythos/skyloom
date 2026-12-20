package knowledgesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
	knowledgetest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgetest"
	openapikeytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/openapikeytest"
)

const knowledgeSyncApplicationWorkspace = "sync-workspace"

// 夹具只替换供应商和索引后端；身份、任务、知识库权限及不可变版本均执行实际服务。
type knowledgeSyncApplicationFixture struct {
	service                 *SyncService
	openApiKeys             *openapikey.Service
	openApiKeyStore         *openapikeytest.MemoryStore
	identities              *iam.Service
	identityRepository      *identitytest.MemoryRepository
	repository              documentsync.TaskRepository
	knowledgeRepository     knowledge.Repository
	knowledge               *knowledge.Service
	backend                 *knowledgeSyncApplicationBackend
	owner, member, platform iam.Principal
	base                    knowledge.KnowledgeBase
	connectors              *knowledgeSyncApplicationConnectors
	tree                    *knowledgeSyncApplicationTree
	wiki                    *knowledgeSyncApplicationWiki
}

func newKnowledgeSyncApplicationFixture(t *testing.T) *knowledgeSyncApplicationFixture {
	t.Helper()
	return newKnowledgeSyncApplicationFixtureWithRepositories(t, knowledgesynctest.NewMemoryRepository(), knowledgetest.NewMemoryRepository())
}

func newKnowledgeSyncApplicationFixtureWithRepositories(t *testing.T, tasks documentsync.TaskRepository, bases knowledge.Repository) *knowledgeSyncApplicationFixture {
	t.Helper()
	f := &knowledgeSyncApplicationFixture{repository: tasks, knowledgeRepository: bases, identityRepository: identitytest.NewMemoryRepository(), backend: &knowledgeSyncApplicationBackend{sources: map[string][]byte{}}}
	f.identities = iam.NewService(f.identityRepository)
	f.seedIdentity(t)
	var err error
	f.knowledge, err = knowledge.New(knowledge.Config{Repository: bases, Backend: f.backend, Cipher: knowledgeSyncApplicationCipher{}, WorkspaceOrganization: func(ctx context.Context, id string) (string, error) {
		workspace, lookupErr := f.identityRepository.FindWorkspace(ctx, id)
		return workspace.OrganizationID, lookupErr
	}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.knowledge.ConfigureOrganizationRuntime(t.Context(), TaskPrincipal(f.platform), knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: iam.DefaultOrganizationID, BaseURL: "https://knowledge.invalid", APIKey: "test-runtime"})
	if err != nil {
		t.Fatal(err)
	}
	f.base = f.createBase(t, knowledgeSyncApplicationWorkspace)
	f.connectors = newKnowledgeSyncApplicationConnectors()
	f.tree = newKnowledgeSyncApplicationTree(f.connectors)
	f.wiki = &knowledgeSyncApplicationWiki{connectors: f.connectors}
	f.wiki.snapshot = knowledgeSyncApplicationWikiSnapshot()
	f.openApiKeyStore = openapikeytest.NewMemoryStore()
	f.openApiKeys = &openapikey.Service{Store: f.openApiKeyStore, Resolve: f.identities.ResolveActivePrincipal}
	f.service = &SyncService{repository: tasks, identities: f.identities, workspaces: f.identityRepository, knowledge: f.knowledge, tree: f.tree, git: f.connectors, wiki: f.wiki, connections: f.connectors, definitions: f.connectors, providerStatuses: f.connectors.providerStatuses, providerRevision: f.connectors.providerRevision, openApiKeys: f.openApiKeys}
	for _, connector := range []string{"enterprise:" + iam.DefaultOrganizationID + ":feishu", "enterprise:" + iam.DefaultOrganizationID + ":lark", "git-github"} {
		if _, err = tasks.SaveCapability(t.Context(), documentsync.Capability{ConnectorID: connector, DocumentSyncEnabled: true}, 0); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *knowledgeSyncApplicationFixture) seedIdentity(t *testing.T) {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	if err := f.identityRepository.CreateOrganization(ctx, iam.Organization{ID: iam.DefaultOrganizationID, Slug: "sync", Name: "Sync", Status: iam.OrganizationActive, Revision: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, workspace := range []string{knowledgeSyncApplicationWorkspace, "other-workspace"} {
		if err := f.identityRepository.CreateWorkspace(ctx, iam.Workspace{ID: workspace, OrganizationID: iam.DefaultOrganizationID, Name: workspace, Status: "active", Revision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"owner", "member", "platform"} {
		if err := f.identityRepository.CreateUser(ctx, iam.User{ID: id, Email: id + "@example.invalid", DisplayName: id, Status: iam.UserActive, Kind: iam.UserKindHuman, Revision: 1}); err != nil {
			t.Fatal(err)
		}
		role := iam.PlatformRoleMember
		if id == "platform" {
			role = iam.PlatformRoleAdmin
		}
		if err := f.identityRepository.UpsertOrganizationMembership(ctx, iam.OrganizationMembership{OrganizationID: iam.DefaultOrganizationID, UserID: id, Role: role}); err != nil {
			t.Fatal(err)
		}
		workspaceRole := iam.WorkspaceMember
		if id == "owner" {
			workspaceRole = iam.WorkspaceAdmin
		}
		if err := f.identityRepository.UpsertMembership(ctx, iam.Membership{UserID: id, WorkspaceID: knowledgeSyncApplicationWorkspace, OrganizationID: iam.DefaultOrganizationID, Role: workspaceRole}); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	f.owner, err = f.identities.ResolveActivePrincipal(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	f.member, err = f.identities.ResolveActivePrincipal(ctx, "member")
	if err != nil {
		t.Fatal(err)
	}
	f.platform, err = f.identities.ResolveActivePrincipal(ctx, "platform")
	if err != nil {
		t.Fatal(err)
	}
}

func (f *knowledgeSyncApplicationFixture) createBase(t *testing.T, workspace string) knowledge.KnowledgeBase {
	t.Helper()
	base, err := f.knowledge.CreateKnowledgeBase(t.Context(), TaskPrincipal(f.platform), knowledge.CreateKnowledgeBaseRequest{OwnerWorkspaceID: workspace, Scope: knowledge.KnowledgeScopeWorkspace, Name: "Integration knowledge"})
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func (f *knowledgeSyncApplicationFixture) apiRequest() knowledgeSyncSaveRequest {
	return knowledgeSyncSaveRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, Name: "Business import", SourceType: "api", KnowledgeBaseID: f.base.ID, FolderPath: "business", APISourceName: "Business API", Frequency: "push"}
}

func (f *knowledgeSyncApplicationFixture) pullRequest(source string) knowledgeSyncSaveRequest {
	value := knowledgeSyncSaveRequest{WorkspaceID: knowledgeSyncApplicationWorkspace, Name: source + " task", SourceType: source, KnowledgeBaseID: f.base.ID, FolderPath: source, Frequency: "manual", ConnectorID: "enterprise-" + source, AuthorizationID: "auth-" + source, Selection: documentsync.Selection{Include: []string{"wiki:root"}}}
	if source == "github_wiki" {
		value.ConnectorID, value.AuthorizationID, value.Repository = "git-github", "git-github", "acme/project"
		value.Selection.Include = []string{"wiki:*"}
	}
	return value
}

type knowledgeSyncApplicationCipher struct{}

func (knowledgeSyncApplicationCipher) Version() string { return "test" }
func (knowledgeSyncApplicationCipher) Wrap(_ context.Context, value, _ []byte) (string, error) {
	return string(value), nil
}
func (knowledgeSyncApplicationCipher) Unwrap(_ context.Context, value, _ string, _ []byte) ([]byte, error) {
	return []byte(value), nil
}

type knowledgeSyncApplicationBackend struct {
	knowledge.Backend
	beforeStore                func()
	mu                         sync.Mutex
	sources                    map[string][]byte
	stores, publishes, deletes int
}

func (*knowledgeSyncApplicationBackend) CreateDraft(_ context.Context, _ knowledge.BackendTarget, input knowledge.CreateDraftRequest) (knowledge.BackendKnowledgeBase, error) {
	return knowledge.BackendKnowledgeBase{ID: input.Namespace}, nil
}
func (b *knowledgeSyncApplicationBackend) StoreDocumentSource(_ context.Context, target knowledge.BackendTarget, documentID, sourceID, name string, content []byte, mediaType string) (knowledge.BackendSource, error) {
	if b.beforeStore != nil {
		b.beforeStore()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	key := "org/" + target.OrganizationID + "/knowledge/" + documentID + "/" + sourceID + "/" + name
	b.sources[key] = append([]byte(nil), content...)
	b.stores++
	sum := sha256.Sum256(content)
	return knowledge.BackendSource{ObjectKey: key, SHA256: hex.EncodeToString(sum[:]), ContentType: mediaType}, nil
}
func (b *knowledgeSyncApplicationBackend) ReadDocumentSource(_ context.Context, _ knowledge.BackendTarget, source knowledge.BackendSource) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	value, exists := b.sources[source.ObjectKey]
	if !exists {
		return nil, knowledge.ErrNotFound
	}
	return append([]byte(nil), value...), nil
}
func (b *knowledgeSyncApplicationBackend) PublishDocumentRevision(_ context.Context, _ knowledge.BackendTarget, _ string, documentID, revisionID, _ string, _ string, _ knowledge.BackendSource) (knowledge.BackendPublishedRevision, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.publishes++
	return knowledgeSyncApplicationPublished(documentID, revisionID), nil
}
func (*knowledgeSyncApplicationBackend) GetDocumentRevisionStatus(_ context.Context, _ knowledge.BackendTarget, documentID, revisionID string) (knowledge.BackendPublishedRevision, error) {
	return knowledgeSyncApplicationPublished(documentID, revisionID), nil
}
func (b *knowledgeSyncApplicationBackend) DeleteDocumentRevision(context.Context, knowledge.BackendTarget, string, string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deletes++
	return nil
}
func knowledgeSyncApplicationPublished(documentID, revisionID string) knowledge.BackendPublishedRevision {
	now := time.Now().UTC()
	return knowledge.BackendPublishedRevision{DocumentID: documentID, VersionID: revisionID, BuildID: "build-" + revisionID, Status: "ready", CheckedAt: &now}
}
