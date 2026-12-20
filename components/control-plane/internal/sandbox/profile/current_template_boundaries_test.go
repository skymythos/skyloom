package environmentconfig_test

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
)

type currentReleaseReadFailure struct {
	ec.Repository
	err error
}

func (r currentReleaseReadFailure) GetRelease(context.Context, ec.ArtifactRef, string) (ec.Release, error) {
	return ec.Release{}, r.err
}

func TestCurrentAgentTemplateRejectsMissingTemplateAndAnonymousUse(t *testing.T) {
	repository := sandboxprofiletest.NewMemoryRepository()
	service, _ := ec.New(repository, testCipher{}, &allowAuthorizer{})
	request := ec.ResolveRequest{ArtifactKind: ec.ArtifactAgent, ArtifactID: "agent", ArtifactVersion: "0.0.0-save.1", TemplateVersion: "current", EnvironmentID: "default", UseID: "missing-template"}
	if _, err := service.ResolveForUse(t.Context(), admin(), request); !errors.Is(err, ec.ErrNotFound) {
		t.Fatalf("missing template must not become an empty configuration: %v", err)
	}
	if _, err := service.ResolveForUse(t.Context(), iam.Principal{}, request); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("anonymous current resolution = %v", err)
	}
	if _, err := repository.GetSnapshotByUseID(t.Context(), admin().SubjectID, request.UseID); !errors.Is(err, ec.ErrNotFound) {
		t.Fatalf("failed current resolution persisted a snapshot: %v", err)
	}
}

func TestCurrentAgentTemplateRejectsInvalidStoredAddressVariables(t *testing.T) {
	repository := sandboxprofiletest.NewMemoryRepository()
	artifact := ec.ArtifactRef{Kind: ec.ArtifactAgent, ID: "agent", Version: "0.0.0-save.1"}
	_, err := repository.SaveTemplate(t.Context(), ec.Template{Artifact: artifact, Content: []byte(`{"addressVariables":{"artifact.TOKEN":"literal-secret"}}`), Revision: 1}, 0)
	if err != nil {
		t.Fatal(err)
	}
	service, _ := ec.New(repository, testCipher{}, &allowAuthorizer{})
	if _, err = service.ResolveForUse(t.Context(), admin(), ec.ResolveRequest{ArtifactKind: artifact.Kind, ArtifactID: artifact.ID, ArtifactVersion: artifact.Version, TemplateVersion: "current", EnvironmentID: "default", UseID: "legacy-invalid"}); !errors.Is(err, ec.ErrInvalid) {
		t.Fatalf("invalid stored address variables were accepted: %v", err)
	}
	releases, err := repository.ListReleases(t.Context(), artifact)
	if err != nil || len(releases) != 0 {
		t.Fatalf("invalid template was frozen: %#v, %v", releases, err)
	}
}

func TestCurrentTemplateDuplicateSnapshotMustHaveMatchingDigest(t *testing.T) {
	for _, readFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "different digest", true: "read unavailable"}[readFailure], func(t *testing.T) {
			repository := sandboxprofiletest.NewMemoryRepository()
			artifact := ec.ArtifactRef{Kind: ec.ArtifactAgent, ID: "agent", Version: "0.0.0-save.1"}
			if _, err := repository.SaveTemplate(t.Context(), ec.Template{Artifact: artifact, Content: []byte(`{"label":"saved"}`), Revision: 1}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.SaveRelease(t.Context(), ec.Release{Artifact: artifact, Version: "0.0.0-template.1", Content: []byte(`{"label":"other"}`), Digest: "conflicting-digest"}); err != nil {
				t.Fatal(err)
			}
			var storage ec.Repository = repository
			want := ec.ErrRevisionConflict
			if readFailure {
				want = errors.New("snapshot store unavailable")
				storage = currentReleaseReadFailure{Repository: repository, err: want}
			}
			service, _ := ec.New(storage, testCipher{}, &allowAuthorizer{})
			request := ec.ResolveRequest{ArtifactKind: artifact.Kind, ArtifactID: artifact.ID, ArtifactVersion: artifact.Version, TemplateVersion: "current", EnvironmentID: "default", UseID: "conflicting-snapshot"}
			if _, err := service.ResolveForUse(t.Context(), admin(), request); !errors.Is(err, want) {
				t.Fatalf("duplicate snapshot resolution = %v, want %v", err, want)
			}
			if _, err := repository.GetSnapshotByUseID(t.Context(), admin().SubjectID, request.UseID); !errors.Is(err, ec.ErrNotFound) {
				t.Fatalf("duplicate snapshot failure persisted a run: %v", err)
			}
		})
	}
}
