package e2bpool

import "context"

// TemplateRepository persists per-cluster E2B template materializations.
type TemplateRepository interface {
	UpsertRelease(ctx context.Context, release TemplateRelease) error
	GetRelease(ctx context.Context, clusterID, logicalKey, imageDigest string) (TemplateRelease, bool, error)
	FindReadyByKey(ctx context.Context, clusterID, logicalKey string) (TemplateRelease, bool, error)
}
