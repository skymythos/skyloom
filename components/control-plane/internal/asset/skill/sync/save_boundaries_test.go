package skillsync_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func syncBoundaryRequest() skillsync.PublishRequest {
	return skillsync.PublishRequest{Scope: skillsync.ScopePublic, WorkspaceID: "team", OwnerUserID: "author", CapabilityID: skillsync.CapabilityIDFor("source", "review"), Name: "review", CredentialSource: gitconnector.CredentialAnonymous, Ref: "main", GitServiceID: "github", Repository: "org/skills", ResolvedCommit: "abcdef123456", Path: "review", Authorize: func(context.Context) error { return nil }, Files: []skillsync.File{{Path: "SKILL.md", Content: []byte("---\nname: review\ndescription: Review changes\n---\nReview carefully.")}, {Path: "scripts/check.sh", Content: []byte("#!/bin/sh\nexit 0\n"), Executable: true}}}
}

func boundarySyncPublisher(t *testing.T) (*skillsync.RegistryPublisher, *registry.Registry) {
	t.Helper()
	capabilities, err := registry.New(registry.NewMemory(), &syncMemoryBlobs{content: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := skillsync.NewRegistryPublisher(capabilities)
	if err != nil {
		t.Fatal(err)
	}
	return publisher, capabilities
}

func TestGitSaveRechecksAuthorizationBeforeChangingCurrentSnapshot(t *testing.T) {
	publisher, capabilities := boundarySyncPublisher(t)
	request := syncBoundaryRequest()
	first, err := publisher.Publish(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}
	before, err := capabilities.GetManaged(t.Context(), p, registry.ScopePublic, "team", registry.KindSkill, "review")
	if err != nil {
		t.Fatal(err)
	}
	request.Files = append(request.Files, skillsync.File{Path: "notes.md", Content: []byte("must not save")})
	calls := 0
	request.Authorize = func(context.Context) error {
		calls++
		if calls == 2 {
			return gitconnector.ErrForbidden
		}
		return nil
	}
	if _, err = publisher.Publish(t.Context(), request); !errors.Is(err, gitconnector.ErrForbidden) || calls != 2 {
		t.Fatalf("revoked during lookup = %v, calls=%d", err, calls)
	}
	after, err := capabilities.GetManaged(t.Context(), p, registry.ScopePublic, "team", registry.KindSkill, "review")
	if err != nil || !reflect.DeepEqual(before, after) || after.Tags["latest"] != first.Version {
		t.Fatalf("revocation changed snapshot = %#v, %v", after, err)
	}
}

func TestGitSaveCannotOverwriteDifferentSourceWithSameSkillName(t *testing.T) {
	publisher, capabilities := boundarySyncPublisher(t)
	request := syncBoundaryRequest()
	first, err := publisher.Publish(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.CapabilityID = "another-git-source"
	if _, err = publisher.Publish(t.Context(), request); !errors.Is(err, registry.ErrNameExists) {
		t.Fatalf("foreign source overwrite = %v", err)
	}
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}
	current, err := capabilities.GetManaged(t.Context(), p, registry.ScopePublic, "team", registry.KindSkill, "review")
	if err != nil || current.ID != first.CapabilityID || current.SourceRevision != 1 || current.Tags["latest"] != first.Version {
		t.Fatalf("source conflict changed current = %#v, %v", current, err)
	}
}

func TestGitSaveAfterDeletionUsesNewIdentityAndKeepsHistoricalPackage(t *testing.T) {
	publisher, capabilities := boundarySyncPublisher(t)
	request := syncBoundaryRequest()
	request.OwnerUserID = ""
	first, err := publisher.Publish(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	p := identity.Principal{SubjectID: "skill-sync", WorkspaceIDs: []string{"team"}}
	current, err := capabilities.GetManaged(t.Context(), p, registry.ScopePublic, "team", registry.KindSkill, "review")
	if err != nil || current.OwnerUserID != "skill-sync" {
		t.Fatalf("sync identity = %#v, %v", current, err)
	}
	if err = capabilities.Delete(t.Context(), p, registry.DeleteRequest{Scope: current.Scope, WorkspaceID: current.WorkspaceID, Kind: current.Kind, Name: current.Name, ExpectedTagRevision: current.TagRevision, SourceRevision: current.SourceRevision + 1}); err != nil {
		t.Fatal(err)
	}
	recreated, err := publisher.Publish(t.Context(), request)
	if err != nil || recreated.CapabilityID == first.CapabilityID {
		t.Fatalf("recreated = %#v, %v", recreated, err)
	}
	if _, err = capabilities.GetReleaseBundle(t.Context(), p, registry.ReleaseBundleRequest{WorkspaceID: "team", CapabilityID: first.CapabilityID, Version: first.Version}); err != nil {
		t.Fatalf("deleted source history = %v", err)
	}
}

type unavailableSyncRegistry struct {
	registry.Service
	err error
}

func (r *unavailableSyncRegistry) GetManaged(context.Context, identity.Principal, registry.Scope, string, registry.Kind, string) (registry.Capability, error) {
	return registry.Capability{}, r.err
}

func (r *unavailableSyncRegistry) SaveCurrent(context.Context, identity.Principal, registry.SaveCurrentRequest) (registry.Capability, error) {
	return registry.Capability{}, r.err
}

func TestGitSaveRejectsMissingOriginOrAuthorizationAndPropagatesStorageFailure(t *testing.T) {
	publisher, capabilities := boundarySyncPublisher(t)
	for _, test := range []struct {
		name string
		edit func(*skillsync.PublishRequest)
		want error
	}{
		{"missing origin", func(r *skillsync.PublishRequest) { r.WorkspaceID = "" }, skillsync.ErrAuthorizationRequired},
		{"personal scope", func(r *skillsync.PublishRequest) { r.Scope = "self" }, skillsync.ErrInvalid},
		{"retired identity", func(r *skillsync.PublishRequest) { r.CapabilityID = "self:author:skill:review" }, skillsync.ErrInvalid},
		{"missing authorization", func(r *skillsync.PublishRequest) { r.Authorize = nil }, skillsync.ErrAuthorizationRequired},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := syncBoundaryRequest()
			test.edit(&request)
			if _, err := publisher.Publish(t.Context(), request); !errors.Is(err, test.want) {
				t.Fatalf("save = %v", err)
			}
		})
	}
	failure := errors.New("registry offline")
	fault := &unavailableSyncRegistry{Service: capabilities, err: failure}
	publisher, err := skillsync.NewRegistryPublisher(fault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = publisher.Publish(t.Context(), syncBoundaryRequest()); !errors.Is(err, failure) {
		t.Fatalf("lookup failure = %v", err)
	}
	skillsync.SetPublisherRegistry(publisher, capabilities)
	if _, err = publisher.Publish(t.Context(), syncBoundaryRequest()); !errors.Is(err, failure) {
		t.Fatalf("save failure = %v", err)
	}
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}
	if _, err = capabilities.GetManaged(t.Context(), p, registry.ScopePublic, "team", registry.KindSkill, "review"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("failed sync created current = %v", err)
	}
	if _, err = skillsync.NewRegistryPublisher(nil); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatalf("nil registry = %v", err)
	}
	if _, err = skillsync.NewRegistryPublisher(struct{ registry.Service }{capabilities}); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatalf("legacy registry without save = %v", err)
	}
}
