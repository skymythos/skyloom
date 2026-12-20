package environmentconfig_test

import (
	"context"
	"errors"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	"testing"
)

type currentTemplateStoreFailure struct {
	ec.Repository
	readError, writeError error
}

func (r currentTemplateStoreFailure) GetTemplate(ctx context.Context, artifact ec.ArtifactRef) (ec.Template, error) {
	if r.readError != nil {
		return ec.Template{}, r.readError
	}
	return r.Repository.GetTemplate(ctx, artifact)
}

func (r currentTemplateStoreFailure) SaveRelease(ctx context.Context, value ec.Release) (ec.Release, error) {
	if r.writeError != nil {
		return ec.Release{}, r.writeError
	}
	return r.Repository.SaveRelease(ctx, value)
}

func TestResourceReviewCurrentTemplateStoreFailuresDoNotFreezeRuns(t *testing.T) {
	for _, operation := range []string{"read", "write"} {
		t.Run(operation, func(t *testing.T) {
			repository := sandboxprofiletest.NewMemoryRepository()
			artifact := ec.ArtifactRef{Kind: ec.ArtifactAgent, ID: "agent", Version: "0.0.0-save.1"}
			if _, err := repository.SaveTemplate(t.Context(), ec.Template{Artifact: artifact, Content: []byte(`{"label":"saved"}`), Revision: 1}, 0); err != nil {
				t.Fatal(err)
			}
			failure := errors.New("configuration store unavailable")
			storage := currentTemplateStoreFailure{Repository: repository}
			if operation == "read" {
				storage.readError = failure
			} else {
				storage.writeError = failure
			}
			service, _ := ec.New(storage, testCipher{}, &allowAuthorizer{})
			request := ec.ResolveRequest{ArtifactKind: artifact.Kind, ArtifactID: artifact.ID, ArtifactVersion: artifact.Version, TemplateVersion: "current", EnvironmentID: "default", UseID: "failed-template-store"}
			if _, err := service.ResolveForUse(t.Context(), admin(), request); !errors.Is(err, failure) {
				t.Fatalf("template %s failure was not returned: %v", operation, err)
			}
			if _, err := repository.GetSnapshotByUseID(t.Context(), admin().SubjectID, request.UseID); !errors.Is(err, ec.ErrNotFound) {
				t.Fatalf("failed template operation persisted a run: %v", err)
			}
			releases, err := repository.ListReleases(t.Context(), artifact)
			if err != nil || len(releases) != 0 {
				t.Fatalf("failed operation persisted a template release: %#v, %v", releases, err)
			}
		})
	}
}
