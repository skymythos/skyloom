package knowledgesync

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

func TestKnowledgeSyncConcurrentOpenApiKeyRotation(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	task := f.save(t, f.apiRequest())
	created := issueSyncKey(t, f, task.ID, 30)
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, e := f.openApiKeys.Rotate(t.Context(), f.owner, openapikey.RotateInput{
				WorkspaceID:      knowledgeSyncApplicationWorkspace,
				KeyID:            created.Key.ID,
				ExpectedRevision: created.Key.Revision,
			})
			done <- e
		}()
	}
	close(start)
	a, b := <-done, <-done
	if (a != nil || !errors.Is(b, openapikey.ErrConflict)) && (b != nil || !errors.Is(a, openapikey.ErrConflict)) {
		t.Fatalf("rotation results: %v, %v", a, b)
	}
}

func TestKnowledgeSyncOpenApiKeyRejectsDisabledCreator(t *testing.T) {
	t.Parallel()
	f := newKnowledgeSyncApplicationFixture(t)
	task := f.save(t, f.apiRequest())
	created := issueSyncKey(t, f, task.ID, 30)
	grant := barrierMachineCtx(t, f, created.Token)
	if err := f.identities.SetUserStatus(t.Context(), f.platform, f.owner.SubjectID, iam.UserSuspended); err != nil {
		t.Fatal(err)
	}
	root, err := f.repository.GetRoot(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.service.validateImportGrant(grant, root); !errors.Is(err, openapikey.ErrInvalidToken) && !errors.Is(err, openapikey.ErrOwnerInactive) {
		t.Fatalf("disabled creator: %v", err)
	}
}
