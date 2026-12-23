package skillsync_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillsynctest"
)

func TestGitSyncSavesChangedContentWithoutPackageVersionBump(t *testing.T) {
	capabilities, err := registry.New(registry.NewMemory(), &syncMemoryBlobs{content: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := skillsync.NewRegistryPublisher(capabilities)
	if err != nil {
		t.Fatal(err)
	}
	request := skillsync.PublishRequest{Scope: skillsync.ScopePublic, WorkspaceID: "team", OwnerUserID: "author", CapabilityID: skillsync.CapabilityIDFor("source", "review"), Name: "review", Owner: "Author", CredentialSource: gitconnector.CredentialAnonymous, Ref: "main", GitServiceID: "github", Repository: "org/skills", ResolvedCommit: "abcdef123456", Path: "review", CommittedAt: time.Now(), Authorize: func(context.Context) error { return nil }, Files: []skillsync.File{{Path: "SKILL.md", Content: []byte("---\nname: review\ndescription: Review changes\nversion: 1.0.0\n---\n# Initial\n")}}}
	first, err := publisher.Publish(t.Context(), request)
	if err != nil || !strings.HasPrefix(first.Version, "0.0.0-saved.") {
		t.Fatalf("first save = %#v, %v", first, err)
	}
	request.Files[0].Content = bytes.ReplaceAll(request.Files[0].Content, []byte("# Initial"), []byte("# Changed"))
	request.ResolvedCommit = "bbbbbb123456"
	second, err := publisher.Publish(t.Context(), request)
	if err != nil || second.Version == first.Version || second.CapabilityID != first.CapabilityID {
		t.Fatalf("changed save = %#v, %v", second, err)
	}
	principal := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}
	resolved, err := capabilities.Resolve(t.Context(), principal, registry.ResolveRequest{WorkspaceID: "team", References: []registry.CapabilityReference{{Kind: registry.KindSkill, Name: "review", Version: "latest"}}})
	if err != nil || resolved.Locks[0].Version != second.Version {
		t.Fatalf("current resolve = %#v, %v", resolved, err)
	}
	current, err := capabilities.GetManaged(t.Context(), principal, registry.ScopePublic, "team", registry.KindSkill, "review")
	if err != nil || current.OwnerUserID != "author" || current.WorkspaceID != "team" || !strings.Contains(current.Releases[0].Manifest.Raw, "type: git") {
		t.Fatalf("Git source provenance = %#v, %v", current, err)
	}
	request.Authorize = func(context.Context) error { return gitconnector.ErrForbidden }
	if _, err = publisher.Publish(t.Context(), request); !errors.Is(err, gitconnector.ErrForbidden) {
		t.Fatalf("revoked sync = %v", err)
	}
}

func TestGitSourceCreationKeepsOriginAuthorAndAllowsWorkspaceMembers(t *testing.T) {
	repository := skillsynctest.NewMemoryRepository()
	coordinator := testCoordinator(t, repository, &fakeGitReader{}, &fakePublisher{})
	service, err := skillsync.NewService(repository, coordinator)
	if err != nil {
		t.Fatal(err)
	}
	author := identity.Principal{SubjectID: "author", DisplayName: "Author", WorkspaceIDs: []string{"team"}}
	request := skillsync.SaveSourceRequest{Scope: skillsync.ScopePublic, WorkspaceID: "team", CredentialSource: gitconnector.CredentialAnonymous, GitServiceID: "github", Repository: "org/skills", Ref: "main", DiscoveryRoot: ".", PollInterval: skillsync.MinimumPollInterval}
	created, err := service.SaveSource(t.Context(), author, request)
	if err != nil || created.OwnerUserID != author.SubjectID || created.WorkspaceID != "team" {
		t.Fatalf("create Git source = %#v, %v", created, err)
	}
	request.ID, request.ExpectedRevision = created.ID, created.Revision
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"team"}}
	outsider := identity.Principal{SubjectID: "outsider", WorkspaceIDs: []string{"other"}}
	if _, err = service.SaveSource(t.Context(), outsider, request); !errors.Is(err, skillsync.ErrInvalid) {
		t.Fatalf("outside workspace changed Git source = %v", err)
	}
	request.Scope = skillsync.ScopeWorkspace
	changed, err := service.SaveSource(t.Context(), member, request)
	if err != nil || changed.OwnerUserID != author.SubjectID || changed.Scope != skillsync.ScopeWorkspace {
		t.Fatalf("change source visibility = %#v, %v", changed, err)
	}
}

type syncMemoryBlobs struct{ content map[string][]byte }

func (s *syncMemoryBlobs) Put(ctx context.Context, source io.Reader, limit int64) (registry.Blob, error) {
	content, err := io.ReadAll(io.LimitReader(source, limit+1))
	if err != nil {
		return registry.Blob{}, err
	}
	if err = ctx.Err(); err != nil {
		return registry.Blob{}, err
	}
	if int64(len(content)) > limit {
		return registry.Blob{}, registry.ErrBlobTooLarge
	}
	digest := sha256.Sum256(content)
	blob := registry.Blob{SHA256: hex.EncodeToString(digest[:]), Size: int64(len(content))}
	s.content[blob.SHA256] = content
	return blob, nil
}

func (s *syncMemoryBlobs) Open(ctx context.Context, digest string) (io.ReadCloser, registry.Blob, error) {
	if err := ctx.Err(); err != nil {
		return nil, registry.Blob{}, err
	}
	content, exists := s.content[digest]
	if !exists {
		return nil, registry.Blob{}, registry.ErrBlobNotFound
	}
	return io.NopCloser(bytes.NewReader(content)), registry.Blob{SHA256: digest, Size: int64(len(content))}, nil
}
