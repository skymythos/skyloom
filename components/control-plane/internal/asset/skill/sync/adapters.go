package skillsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
	"github.com/google/uuid"
)

type SyncCredentialResolver interface {
	ResolveReadOnlySync(context.Context, gitconnector.ReadOnlySyncRequest) (gitconnector.ResolvedSyncCredential, error)
}

type GitCLIReader struct{ credentials SyncCredentialResolver }

func NewGitCLIReader(credentials SyncCredentialResolver) (*GitCLIReader, error) {
	if credentials == nil {
		return nil, ErrInvalid
	}
	return &GitCLIReader{credentials: credentials}, nil
}

func (r *GitCLIReader) Read(ctx context.Context, request GitReadRequest) (GitSnapshot, error) {
	if !syncRefPattern.MatchString(request.Ref) {
		return GitSnapshot{}, ErrInvalid
	}
	credential, err := r.credentials.ResolveReadOnlySync(ctx, request.Credential)
	if err != nil {
		return GitSnapshot{}, err
	}
	repository, err := repositoryURL(credential.Connector.BaseURL, request.Repository)
	if err != nil {
		return GitSnapshot{}, err
	}
	directory, err := os.MkdirTemp("", "fusion-skill-sync-")
	if err != nil {
		return GitSnapshot{}, err
	}
	defer os.RemoveAll(directory)
	environment := append(cleanGitEnvironment(), "GIT_ASKPASS=/usr/bin/false", "GIT_TERMINAL_PROMPT=0", "FUSION_GIT_SYNC_TOKEN="+credential.Secret, "FUSION_GIT_SYNC_USERNAME="+syncUsername(credential.Connector.Provider))
	for _, args := range [][]string{{"init", "--quiet"}, {"remote", "add", "origin", repository}, {"fetch", "--quiet", "--depth=1", "origin", request.Ref}, {"checkout", "--quiet", "--detach", "FETCH_HEAD"}} {
		command := newSyncGitCommand(ctx, args)
		command.Dir = directory
		command.Env = environment
		if output, runErr := command.CombinedOutput(); runErr != nil {
			return GitSnapshot{}, fmt.Errorf("git %s: %w: %s", args[0], runErr, redactSyncError(string(output), credential.Secret, syncUsername(credential.Connector.Provider)))
		}
	}
	command := exec.CommandContext(ctx, "git", "show", "-s", "--format=%H%n%cI", "HEAD")
	command.Dir = directory
	output, err := command.Output()
	if err != nil {
		return GitSnapshot{}, err
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != 2 {
		return GitSnapshot{}, ErrInvalid
	}
	committedAt, err := time.Parse(time.RFC3339, lines[1])
	if err != nil {
		return GitSnapshot{}, err
	}
	skills, err := readCheckoutSkills(directory)
	if err != nil {
		return GitSnapshot{}, err
	}
	return GitSnapshot{ResolvedCommit: lines[0], CommittedAt: committedAt, Skills: skills}, nil
}

func repositoryURL(baseURL, repository string) (string, error) {
	if !regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+$`).MatchString(repository) {
		return "", ErrInvalid
	}
	return strings.TrimSuffix(baseURL, "/") + "/" + strings.TrimSuffix(repository, ".git") + ".git", nil
}

func readCheckoutSkills(root string) ([]GitSkill, error) {
	var roots []string
	err := filepath.WalkDir(root, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if !entry.IsDir() && entry.Name() == "SKILL.md" {
			roots = append(roots, filepath.Dir(current))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(roots)
	rootSet := map[string]struct{}{}
	for _, value := range roots {
		rootSet[value] = struct{}{}
	}
	compiler, _ := skillbundle.New(skillbundle.DefaultLimits)
	result := make([]GitSkill, 0, len(roots))
	for _, skillRoot := range roots {
		var files []File
		err := filepath.WalkDir(skillRoot, func(current string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() && current != skillRoot {
				if _, nested := rootSet[current]; nested {
					return filepath.SkipDir
				}
			}
			if entry.IsDir() {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("forbidden Git file type %s", current)
			}
			opened, err := os.Open(current)
			if err != nil {
				return err
			}
			content, readErr := io.ReadAll(io.LimitReader(opened, skillbundle.DefaultMaxFileBytes+1))
			closeErr := opened.Close()
			if readErr != nil || closeErr != nil {
				return errors.Join(readErr, closeErr)
			}
			relative, _ := filepath.Rel(skillRoot, current)
			files = append(files, File{Path: filepath.ToSlash(relative), Content: content, Executable: info.Mode()&0o111 != 0})
			return nil
		})
		if err != nil {
			return nil, err
		}
		bundleInput := make([]skillbundle.File, 0, len(files))
		for _, file := range files {
			mode := fs.FileMode(0o644)
			if file.Executable {
				mode = 0o755
			}
			bundleInput = append(bundleInput, skillbundle.File{Path: file.Path, Mode: mode, Content: file.Content})
		}
		compiled, _ := compiler.Compile(bundleInput)
		relative, _ := filepath.Rel(root, skillRoot)
		if relative == "." {
			relative = "."
		}
		name := compiled.Metadata.Name
		if name == "" {
			name = strings.ToLower(strings.ReplaceAll(filepath.Base(skillRoot), "_", "-"))
		}
		result = append(result, GitSkill{Path: filepath.ToSlash(relative), Name: name, Version: compiled.Metadata.Version, Files: files})
	}
	return result, nil
}

type currentRegistry interface {
	SaveCurrent(context.Context, identity.Principal, capabilityregistry.SaveCurrentRequest) (capabilityregistry.Capability, error)
}

type RegistryPublisher struct {
	registry capabilityregistry.Service
	current  currentRegistry
}

func NewRegistryPublisher(registry capabilityregistry.Service) (*RegistryPublisher, error) {
	if registry == nil {
		return nil, ErrInvalid
	}
	current, ok := registry.(currentRegistry)
	if !ok {
		return nil, ErrInvalid
	}
	return &RegistryPublisher{registry: registry, current: current}, nil
}

func (p *RegistryPublisher) Publish(ctx context.Context, request PublishRequest) (PublishResult, error) {
	if err := validatePublication(request); err != nil {
		return PublishResult{}, err
	}
	if request.WorkspaceID == "" || request.Scope != ScopeWorkspace && request.Scope != ScopePublic {
		return PublishResult{}, ErrAuthorizationRequired
	}
	if err := request.Authorize(ctx); err != nil {
		return PublishResult{}, err
	}
	principal := syncPrincipal(request)
	id, revision, err := p.currentIdentity(ctx, principal, request)
	if err != nil {
		return PublishResult{}, err
	}
	files := make([]skillbundle.File, 0, len(request.Files))
	for _, file := range request.Files {
		mode := fs.FileMode(0o644)
		if file.Executable {
			mode = 0o755
		}
		files = append(files, skillbundle.File{Path: file.Path, Mode: mode, Content: file.Content})
	}
	owner := strings.TrimSpace(request.Owner)
	if owner == "" {
		owner = "Git Sync"
	}
	if err := request.Authorize(ctx); err != nil {
		return PublishResult{}, err
	}
	value, err := p.current.SaveCurrent(ctx, principal, capabilityregistry.SaveCurrentRequest{CapabilityID: id, Scope: capabilityregistry.Scope(request.Scope), WorkspaceID: request.WorkspaceID, OwnerUserID: principal.SubjectID, Name: request.Name, DisplayName: request.Name, Owner: owner, Revision: revision, Files: files, SourceManifest: syncManifest(request)})
	if err != nil {
		return PublishResult{}, err
	}
	return PublishResult{CapabilityID: value.ID, Version: value.Tags["latest"]}, nil
}

func (p *RegistryPublisher) currentIdentity(ctx context.Context, principal identity.Principal, request PublishRequest) (string, uint64, error) {
	existing, err := p.registry.GetManaged(ctx, principal, capabilityregistry.Scope(request.Scope), request.WorkspaceID, capabilityregistry.KindSkill, request.Name)
	if errors.Is(err, capabilityregistry.ErrNotFound) {
		return request.CapabilityID, 1, nil
	}
	if err != nil {
		return "", 0, err
	}
	if existing.ID != request.CapabilityID {
		return "", 0, capabilityregistry.ErrNameExists
	}
	if existing.Deleted {
		return existing.ID + ":" + uuid.NewString(), 1, nil
	}
	return existing.ID, existing.SourceRevision + 1, nil
}

func syncPrincipal(request PublishRequest) identity.Principal {
	subject := request.OwnerUserID
	if subject == "" {
		subject = "skill-sync"
	}
	roles := []identity.Role{identity.RoleWorkspaceAdmin}
	if request.Scope == ScopePublic {
		roles = append(roles, identity.RolePlatformAdmin)
	}
	return identity.Principal{SubjectID: subject, Roles: roles, WorkspaceIDs: []string{request.WorkspaceID}, Memberships: []identity.Membership{{WorkspaceID: request.WorkspaceID, Role: identity.WorkspaceAdmin}}}
}

func syncManifest(request PublishRequest) string {
	return fmt.Sprintf("source:\n  type: git\n  serviceId: %q\n  repository: %q\n  ref: %q\n  commit: %q\n  path: %q\n  committedAt: %q\n", request.GitServiceID, request.Repository, request.Ref, request.ResolvedCommit, request.Path, request.CommittedAt.UTC().Format(time.RFC3339))
}

var _ GitReader = (*GitCLIReader)(nil)
var _ Publisher = (*RegistryPublisher)(nil)
