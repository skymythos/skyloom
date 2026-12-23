package application

import (
	"context"

	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
)

type diagnosticSourceBodies struct {
	*knowledge.S3SourceObjectStore
}

func (s diagnosticSourceBodies) Delete(ctx context.Context, key string) error {
	return s.DeleteDiagnosticExecution(ctx, key)
}

// configureDiagnosticCollection 将诊断回执接入持久元数据和已有私有正文存储；装配失败阻止启动。
func configureDiagnosticCollection(f foundation, s services, d *appdiag.Service) error {
	if d == nil || f.stores == nil || s.knowledge.sources == nil {
		return failStartup(2, "configure diagnostic execution storage", diagnosticexecution.ErrInvalid)
	}
	repository, err := diagnosticexecution.NewPostgresRepository(f.stores.postgresPool)
	if err != nil {
		return failStartup(2, "open diagnostic execution repository", err)
	}
	if err := migrateForStartup(false, repository.Migrate); err != nil {
		return failStartup(2, "migrate diagnostic execution repository", err)
	}
	d.Executions = &diagnosticexecution.Service{
		Repository: repository,
		Bodies:     diagnosticSourceBodies{s.knowledge.sources},
		Authorize:  d.AuthorizeScope,
	}
	return nil
}
