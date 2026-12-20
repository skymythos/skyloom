package knowledgesync

import (
	"context"
	"errors"
	"testing"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	openapikeyhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/openapikey"
)

type tokenBarrierSignalKey struct{}
type tokenBarrierRepository struct {
	documentsync.TaskRepository
}

func (r tokenBarrierRepository) WithRootWrite(ctx context.Context, id string, fn func(context.Context) error) error {
	if signal, ok := ctx.Value(tokenBarrierSignalKey{}).(chan struct{}); ok {
		close(signal)
	}
	return r.TaskRepository.WithRootWrite(ctx, id, fn)
}

func openApiBarrierFixture(t *testing.T) (*knowledgeSyncApplicationFixture, documentsync.SourceRoot, openapikey.CreatedKey, knowledgeSyncImporter) {
	t.Helper()
	f := newKnowledgeSyncApplicationFixture(t)
	task := f.save(t, f.apiRequest())
	wrapped := tokenBarrierRepository{TaskRepository: f.repository}
	f.repository, f.service.repository = wrapped, wrapped
	created := issueSyncKey(t, f, task.ID, 30)
	root, err := f.repository.GetRoot(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	provider := &knowledgeSyncRunProvider{service: f.service, root: root, apiDocument: &documentsync.ProviderDocument{}}
	return f, root, created, knowledgeSyncImporter{service: f.service, root: root, provider: provider}
}

func barrierMachineCtx(t *testing.T, f *knowledgeSyncApplicationFixture, rawToken string) context.Context {
	t.Helper()
	caller, err := f.openApiKeys.Authenticate(t.Context(), rawToken)
	if err != nil {
		t.Fatal(err)
	}
	return openapikeyhttp.WithRawBearer(openapikey.WithCaller(t.Context(), caller), rawToken)
}

func openApiBarrierMutate(ctx context.Context, f *knowledgeSyncApplicationFixture, key openapikey.Key, action string) error {
	if action == "revoke" {
		_, err := f.openApiKeys.Revoke(ctx, f.owner, key.WorkspaceID, key.ID, key.Revision)
		return err
	}
	_, err := f.openApiKeys.Rotate(ctx, f.owner, openapikey.RotateInput{
		WorkspaceID:      key.WorkspaceID,
		KeyID:            key.ID,
		ExpectedRevision: key.Revision,
	})
	return err
}

func TestKnowledgeSyncOpenApiKeyMutationAbortsImportBeforeWrite(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"revoke", "rotate"} {
		t.Run(action, func(t *testing.T) {
			f, _, created, importer := openApiBarrierFixture(t)
			grant := barrierMachineCtx(t, f, created.Token)
			if err := openApiBarrierMutate(t.Context(), f, created.Key, action); err != nil {
				t.Fatal(err)
			}
			_, err := importer.Import(grant, documentsync.ImportRequest{ExternalDocumentID: "record", Name: "Record", Path: "record.md", MediaType: "text/markdown", Content: []byte("body")})
			if !errors.Is(err, openapikey.ErrInvalidToken) {
				t.Fatalf("stale importer: %v", err)
			}
			if docs := f.documents(t); len(docs) != 0 {
				t.Fatalf("stale importer wrote %d documents", len(docs))
			}
		})
	}
}

func TestKnowledgeSyncOpenApiKeyWriteCompletesAndNextImportFails(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"revoke", "rotate"} {
		t.Run(action, func(t *testing.T) {
			f, _, created, importer := openApiBarrierFixture(t)
			entered, release := make(chan struct{}), make(chan struct{})
			f.backend.beforeStore = func() { close(entered); <-release }
			grant := barrierMachineCtx(t, f, created.Token)
			written := make(chan error, 1)
			go func() {
				_, writtenErr := importer.Import(grant, documentsync.ImportRequest{ExternalDocumentID: "record", Name: "Record", Path: "record.md", MediaType: "text/markdown", Content: []byte("body")})
				written <- writtenErr
			}()
			<-entered
			if err := openApiBarrierMutate(t.Context(), f, created.Key, action); err != nil {
				t.Fatal(err)
			}
			close(release)
			if err := <-written; err != nil {
				t.Fatal(err)
			}
			if docs := f.documents(t); len(docs) != 1 {
				t.Fatalf("completed write has %d documents", len(docs))
			}
			if _, err := importer.Import(grant, documentsync.ImportRequest{ExternalDocumentID: "record-2", Name: "Record 2", Path: "record-2.md", MediaType: "text/markdown", Content: []byte("body2")}); !errors.Is(err, openapikey.ErrInvalidToken) {
				t.Fatalf("subsequent stale import: %v", err)
			}
		})
	}
}
