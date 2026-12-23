package application

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
)

// knowledgeModule 是知识域的装配结果：项目知识、知识源对象存储、群聊权威和知识库服务。
type knowledgeModule struct {
	projects  projectknowledge.Service
	sources   *knowledge.S3SourceObjectStore
	groupChat *groupchat.Service
	base      *knowledge.Service
}

// knowledgeDeps 列出知识域依赖的前序段落产物。
type knowledgeDeps struct {
	memory          store.Store
	pool            *pgxpool.Pool
	projectRepo     projectknowledge.Repository
	baseRepo        knowledge.Repository
	keyProvider     *llmgateway.AESKeyProvider
	gatewayRegistry *llmgateway.Registry
	identity        *identity.Service
	skipMigrations  bool
}

// buildKnowledge 依次创建项目知识、知识源存储、群聊权威和知识库服务，并按环境变量引导 LightRAG 组织运行时。
func buildKnowledge(ctx context.Context, deps knowledgeDeps) (knowledgeModule, error) {
	projects, err := projectknowledge.New(deps.projectRepo)
	if err != nil {
		return knowledgeModule{}, failStartup(1, "open project knowledge service", err)
	}
	assertionKey := []byte(os.Getenv("FUSION_LIGHTRAG_NAMESPACE_ASSERTION_KEY"))
	sources, err := knowledge.NewS3SourceObjectStore(knowledge.S3SourceObjectConfig{
		Endpoint: os.Getenv("FUSION_KNOWLEDGE_S3_ENDPOINT"), Bucket: os.Getenv("FUSION_KNOWLEDGE_S3_BUCKET"),
		AccessKey: os.Getenv("FUSION_KNOWLEDGE_S3_ACCESS_KEY"), SecretKey: os.Getenv("FUSION_KNOWLEDGE_S3_SECRET_KEY"),
		Region: os.Getenv("FUSION_KNOWLEDGE_S3_REGION"), Secure: envEnabled("FUSION_KNOWLEDGE_S3_SECURE"),
	})
	if err != nil {
		return knowledgeModule{}, failStartup(1, "configure Knowledge source object storage", err)
	}
	groupChat, err := openGroupChat(deps.pool, sources, deps.skipMigrations)
	if err != nil {
		return knowledgeModule{}, err
	}
	if err = groupChat.SetMemoryStore(deps.memory); err != nil {
		return knowledgeModule{}, err
	}
	base, err := openKnowledgeBase(deps, assertionKey, sources)
	if err != nil {
		return knowledgeModule{}, err
	}
	if err = bootstrapLightRAGRuntime(ctx, base); err != nil {
		return knowledgeModule{}, err
	}
	return knowledgeModule{projects: projects, sources: sources, groupChat: groupChat, base: base}, nil
}

// openGroupChat 迁移群聊表、打开群聊权威并合并旧频道。升级一次性命令跳过迁移。
func openGroupChat(pool *pgxpool.Pool, sources *knowledge.S3SourceObjectStore, skipMigrations bool) (*groupchat.Service, error) {
	if err := migrateForStartup(skipMigrations, func(ctx context.Context) error { return groupchat.Migrate(ctx, pool) }); err != nil {
		return nil, StartupError(2)
	}
	service, err := groupchat.Open(pool, sources)
	if err != nil {
		return nil, failStartup(2, "configure group chat authority", nil, "reason", "groupchat_setup_failed")
	}
	if err = migrateForStartup(skipMigrations, service.ConsolidateLegacyChannels); err != nil {
		return nil, StartupError(2)
	}
	return service, nil
}

// openKnowledgeBase 创建 LightRAG 后端和知识库服务。
func openKnowledgeBase(deps knowledgeDeps, assertionKey []byte, sources *knowledge.S3SourceObjectStore) (*knowledge.Service, error) {
	backend, err := knowledge.NewLightRAGBackend(safehttp.New(30*time.Second), assertionKey, sources)
	if err != nil {
		return nil, failStartup(1, "configure LightRAG backend", err)
	}
	service, err := knowledge.New(knowledge.Config{
		Repository: deps.baseRepo, Backend: backend, Cipher: deps.keyProvider, GatewayModels: deps.gatewayRegistry,
		ValidateWorkspace:     workspaceValidator(deps.identity),
		WorkspaceOrganization: workspaceOrganizationResolver(deps.identity),
		WorkspaceNames: func(ctx context.Context) (map[string]string, error) {
			principal, ok := identity.PrincipalFromContext(ctx)
			if !ok || !principal.IsPlatformAdmin() {
				return nil, knowledge.ErrForbidden
			}
			values, listErr := deps.identity.ListWorkspaces(ctx, principal)
			if listErr != nil {
				return nil, listErr
			}
			names := map[string]string{}
			for _, value := range values {
				names[value.ID] = value.Name
			}
			return names, nil
		},
	})
	if err != nil {
		return nil, failStartup(1, "open knowledge base service", err)
	}
	return service, nil
}

// workspaceValidator 返回知识库用的工作区校验函数，把身份域错误转换为知识域错误。
func workspaceValidator(identityService *identity.Service) func(context.Context, string) error {
	return func(ctx context.Context, workspaceID string) error {
		return mapWorkspaceValidation(identityService.CanUseWorkspaceOrganization(ctx, workspaceID))
	}
}

// workspaceOrganizationResolver 返回知识库用的工作区到组织的解析函数。
func workspaceOrganizationResolver(identityService *identity.Service) func(context.Context, string) (string, error) {
	return func(ctx context.Context, workspaceID string) (string, error) {
		organizationID, err := identityService.WorkspaceOrganization(ctx, workspaceID)
		if errors.Is(err, identity.ErrNotFound) {
			return "", knowledge.ErrNotFound
		}
		return organizationID, err
	}
}

// mapWorkspaceValidation 把身份域的校验错误转换为知识域的错误。
func mapWorkspaceValidation(validationErr error) error {
	switch {
	case validationErr == nil:
		return nil
	case errors.Is(validationErr, identity.ErrNotFound):
		return knowledge.ErrNotFound
	case errors.Is(validationErr, context.Canceled), errors.Is(validationErr, context.DeadlineExceeded):
		return validationErr
	default:
		return knowledge.ErrForbidden
	}
}

// bootstrapLightRAGRuntime 在三个 FUSION_LIGHTRAG_* 变量任一已设置时，确保该组织的 LightRAG 运行时存在。
func bootstrapLightRAGRuntime(ctx context.Context, service *knowledge.Service) error {
	organizationID, baseURL, apiKey := strings.TrimSpace(os.Getenv("FUSION_LIGHTRAG_ORG_ID")), strings.TrimSpace(os.Getenv("FUSION_LIGHTRAG_BASE_URL")), os.Getenv("FUSION_LIGHTRAG_API_KEY")
	if organizationID == "" && baseURL == "" && apiKey == "" {
		return nil
	}
	if organizationID == "" || baseURL == "" || apiKey == "" {
		return failStartup(1, "incomplete LightRAG Runtime bootstrap configuration", nil)
	}
	principal := knowledge.Principal{SubjectID: "environment", SystemAdmin: true}
	_, err := service.GetOrganizationRuntime(ctx, principal, organizationID)
	if errors.Is(err, knowledge.ErrNotFound) {
		_, err = service.ConfigureOrganizationRuntime(ctx, principal, knowledge.ConfigureOrganizationRuntimeRequest{OrganizationID: organizationID, BaseURL: baseURL, APIKey: apiKey})
	}
	if err != nil {
		return failStartup(1, "bootstrap LightRAG Org Runtime", err)
	}
	return nil
}
