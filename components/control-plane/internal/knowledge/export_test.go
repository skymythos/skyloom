package knowledge

import (
	"context"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	KnowledgeObservationConcurrency = knowledgeObservationConcurrency
	LightRAGInternalPrefix          = lightRAGInternalPrefix
	DocumentRevisionColumns         = documentRevisionColumns
	MaxKnowledgeTextBytes           = maxKnowledgeTextBytes
)

type (
	QualityRepository       = qualityRepository
	MemorySourceObjectStore = memorySourceObjectStore
)

var (
	ForEachBounded                 = forEachBounded
	NormalizeKnowledgeUploadType   = normalizeKnowledgeUploadType
	ValidateKnowledgeUploadContent = validateKnowledgeUploadContent
	CanonicalKnowledgeBaseID       = canonicalKnowledgeBaseID
	KnowledgeNamespace             = knowledgeNamespace
	NewMemorySourceObjectStore     = newMemorySourceObjectStore
	BuildNamespaceEmbedding        = namespaceEmbedding
	QualityContext                 = qualityContext
	QualityID                      = qualityID
	HasString                      = hasString
	CloneKnowledgeBase             = cloneKnowledgeBase
	KnowledgeUploadTypeAllowed     = knowledgeUploadTypeAllowed
	EmbeddingAcknowledged          = embeddingAcknowledged
)

func NewTestService(repository Repository, now func() time.Time, quality QualityRuntime) *Service {
	return &Service{repository: repository, now: now, quality: quality}
}

func GetRepository(s *Service) Repository { return s.repository }

func SetRepository(s *Service, r Repository) { s.repository = r }

func GetBackend(s *Service) Backend { return s.backend }

func SetBackend(s *Service, b Backend) { s.backend = b }

func SetNow(s *Service, fn func() time.Time) { s.now = fn }

func Now(s *Service) time.Time { return s.now() }

func GetGatewayModels(s *Service) GatewayModelResolver { return s.gatewayModels }

func SetGatewayModels(s *Service, g GatewayModelResolver) { s.gatewayModels = g }

func SetValidateWorkspace(s *Service, fn func(context.Context, string) error) {
	s.validateWorkspace = fn
}

func PoolForTest(r *PostgresRepository) *pgxpool.Pool { return r.pool }

func SetSignerNow(s *TaskAccessSigner, fn func() time.Time) { s.now = fn }

func SignTaskAccess(s *TaskAccessSigner, claims TaskDelegation) (string, error) {
	return s.sign(claims)
}

func VerifyTaskAccess(s *TaskAccessSigner, value string) (TaskDelegation, error) {
	return s.verify(value)
}

func RecallTaskForTest(ctx context.Context, s *Service, claims TaskDelegation, query string, limit int) (TaskRecallResult, error) {
	return s.recallTask(ctx, claims, query, limit)
}

func ReportQualityForTest(ctx context.Context, s *Service, claims TaskDelegation, v QualityUsageRequest) (QualityReceipt, error) {
	return s.reportQuality(ctx, claims, v)
}

func ReportQualityHookForTest(ctx context.Context, s *Service, claims TaskDelegation, v QualityHookRequest) (QualityReceipt, error) {
	return s.reportQualityHook(ctx, claims, v)
}

func CanReadForTest(ctx context.Context, s *Service, principal Principal, base KnowledgeBase) (bool, error) {
	return s.canRead(ctx, principal, base)
}

func RequireKnowledgeEditorForTest(ctx context.Context, s *Service, principal Principal, id string) (KnowledgeBase, error) {
	return s.requireKnowledgeEditor(ctx, principal, id)
}

func RetrySavedDocumentIndexForTest(ctx context.Context, s *Service, target BackendTarget, backend DocumentWorkspaceBackend, base KnowledgeBase, doc Document, rev DocumentRevision) (BackendPublishedRevision, error) {
	return s.retrySavedDocumentIndex(ctx, target, backend, base, doc, rev)
}

func GetQualityForTest(s *Service) QualityRuntime { return s.quality }

func CredentialSourceForTest(b WorkspaceEmbeddingBinding) llmgateway.CredentialSource {
	return b.credentialSource()
}

func SourceStoreValues(s *MemorySourceObjectStore) map[string][]byte {
	return s.values
}
