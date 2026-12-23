package skillsync_test

import (
	"context"
	"errors"
	"testing"

	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestSourceCredentialOwnerIsAssignedByServerAndPublicCannotUsePrivateGrant(t *testing.T) {
	principal := identity.Principal{SubjectID: "alice"}
	source := skillsync.Source{Scope: skillsync.ScopeWorkspace, WorkspaceID: "workspace", OwnerUserID: "alice", CredentialSource: gitconnector.CredentialUser, CredentialOwnerUserID: "someone-else", Ref: "main"}
	if err := skillsync.AssignCredentialOwner(principal, &source); err != nil || source.CredentialOwnerUserID != "alice" {
		t.Fatalf("owner %#v %v", source, err)
	}
	source.Scope = skillsync.ScopePublic
	if err := skillsync.ValidateCredential(source); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatal("public private grant accepted", err)
	}
	source.Scope, source.WorkspaceID, source.CredentialSource, source.CredentialOwnerUserID = skillsync.ScopeWorkspace, "workspace", gitconnector.CredentialWorkspace, ""
	if err := skillsync.ValidateCredential(source); err != nil {
		t.Fatal(err)
	}
	source.CredentialSource = ""
	if err := skillsync.ValidateCredential(source); !errors.Is(err, skillsync.ErrAuthorizationRequired) {
		t.Fatal(err)
	}
}

type authorizationReader struct {
	*fakeGitReader
	onRead func()
	denied *bool
}

func (r authorizationReader) Read(ctx context.Context, request skillsync.GitReadRequest) (skillsync.GitSnapshot, error) {
	snapshot, err := r.fakeGitReader.Read(ctx, request)
	if r.onRead != nil {
		r.onRead()
	}
	return snapshot, err
}
func (r authorizationReader) Authorize(context.Context, skillsync.GitReadRequest) error {
	if r.denied != nil && *r.denied {
		return gitconnector.ErrForbidden
	}
	return nil
}

func TestSourceChangeDuringReadPreventsPublishing(t *testing.T) {
	repository, source := testRepository(t)
	reader := authorizationReader{fakeGitReader: &fakeGitReader{snapshots: map[string]skillsync.GitSnapshot{source.ID: snapshot("abcdef123456", skill("skills/one", "one", "1.0.0"))}}, onRead: func() {
		changed := source
		changed.Paused = true
		if _, err := repository.SaveSource(t.Context(), changed, source.Revision); err != nil {
			t.Fatal(err)
		}
	}}
	publisher := &fakePublisher{}
	coordinator := testCoordinator(t, repository, reader, publisher)
	if _, err := coordinator.SyncSource(t.Context(), source.ID); !errors.Is(err, skillsync.ErrRevision) {
		t.Fatal(err)
	}
	if publisher.CallCount() != 0 {
		t.Fatal("stale source published")
	}
}

type revokingPublisher struct {
	*fakePublisher
	denied *bool
}

func (p revokingPublisher) Publish(ctx context.Context, request skillsync.PublishRequest) (skillsync.PublishResult, error) {
	if err := request.Authorize(ctx); err != nil {
		return skillsync.PublishResult{}, err
	}
	result, err := p.fakePublisher.Publish(ctx, request)
	*p.denied = true
	return result, err
}

func TestRevocationStopsLaterPublicationWithoutUndoingCompletedArtifact(t *testing.T) {
	repository, source := testRepository(t)
	denied := false
	reader := authorizationReader{fakeGitReader: &fakeGitReader{snapshots: map[string]skillsync.GitSnapshot{source.ID: snapshot("abcdef123456", skill("skills/a", "one", "1.0.0"), skill("skills/b", "two", "1.0.0"))}}, denied: &denied}
	publisher := revokingPublisher{fakePublisher: &fakePublisher{}, denied: &denied}
	coordinator := testCoordinator(t, repository, reader, publisher)
	run, err := coordinator.SyncSource(t.Context(), source.ID)
	if err != nil || len(run.Items) != 2 || publisher.CallCount() != 1 || run.Items[0].Status != skillsync.ItemPublished || run.Items[1].Status != skillsync.ItemFailed {
		t.Fatalf("run %#v %v", run, err)
	}
	if !errors.Is(run.Items[1].Err, gitconnector.ErrForbidden) {
		t.Fatal(run.Items[1].Err)
	}
}

func TestPrivatePublicationRequiresOwnerScopeAndAuthorizationCallback(t *testing.T) {
	request := skillsync.PublishRequest{Scope: skillsync.ScopePublic, Ref: "main", CredentialSource: gitconnector.CredentialWorkspace, WorkspaceID: "workspace", Authorize: func(context.Context) error { return nil }}
	if err := skillsync.ValidatePublication(request); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatal(err)
	}
	request.Scope, request.CredentialSource, request.CredentialOwnerUserID, request.OwnerUserID = "self", gitconnector.CredentialUser, "alice", "bob"
	if err := skillsync.ValidatePublication(request); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatal(err)
	}
	request.Scope, request.WorkspaceID, request.OwnerUserID, request.Authorize = skillsync.ScopeWorkspace, "workspace", "alice", nil
	if err := skillsync.ValidatePublication(request); !errors.Is(err, skillsync.ErrAuthorizationRequired) {
		t.Fatal(err)
	}
	if value := skillsync.RedactSyncError("rejected test-secret", "test-secret", "oauth2"); value != "rejected [redacted]" {
		t.Fatal(value)
	}
}

func TestSourceReauthorizationPreservesScopeAndAssignsCurrentOwner(t *testing.T) {
	repository, _ := testRepository(t)
	coordinator := testCoordinator(t, repository, &fakeGitReader{}, &fakePublisher{})
	service, err := skillsync.NewService(repository, coordinator)
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.Principal{SubjectID: "alice", DisplayName: "Alice", Memberships: []identity.Membership{{WorkspaceID: "a", Role: identity.WorkspaceAdmin}, {WorkspaceID: "b", Role: identity.WorkspaceMember}}}
	request := skillsync.SaveSourceRequest{CredentialSource: gitconnector.CredentialUser, GitServiceID: "github", Repository: "org/private", Ref: "main", DiscoveryRoot: "skills", Scope: skillsync.ScopeWorkspace, WorkspaceID: "a", PollInterval: skillsync.MinimumPollInterval}
	saved, err := service.SaveSource(t.Context(), admin, request)
	if err != nil || saved.CredentialOwnerUserID != "alice" || saved.Owner != "Alice" {
		t.Fatalf("saved %#v %v", saved, err)
	}
	request.ID, request.ExpectedRevision, request.CredentialSource = saved.ID, saved.Revision, gitconnector.CredentialWorkspace
	restored, err := service.SaveSource(t.Context(), admin, request)
	if err != nil || restored.CredentialOwnerUserID != "" || restored.Repository != saved.Repository || restored.Scope != saved.Scope {
		t.Fatalf("restored %#v %v", restored, err)
	}
	if _, err := service.SaveSource(t.Context(), admin, request); !errors.Is(err, skillsync.ErrRevision) {
		t.Fatal(err)
	}
	request.WorkspaceID, request.ExpectedRevision = "b", restored.Revision
	if _, err := service.SaveSource(t.Context(), admin, request); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatal(err)
	}
	request.WorkspaceID, request.Scope = "", skillsync.ScopePublic
	if _, err := service.SaveSource(t.Context(), admin, request); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatal(err)
	}
	request.WorkspaceID, request.Scope, request.Ref = "a", skillsync.ScopeWorkspace, "--upload-pack=malicious"
	if _, err := service.SaveSource(t.Context(), admin, request); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatal(err)
	}
}
