package skillsync

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid        = errors.New("invalid skill source")
	ErrNotFound       = errors.New("skill source not found")
	ErrRevision       = errors.New("skill source revision conflict")
	ErrSyncInProgress = errors.New("skill source sync already in progress")
)

const (
	MinimumPollInterval = 5 * time.Minute
	MaximumPollInterval = 24 * time.Hour
)

type Scope string

const (
	ScopePublic    Scope = "public"
	ScopeWorkspace Scope = "workspace_private"
)

type Source struct {
	CredentialSource      gitconnector.CredentialSource `json:"credentialSource"`
	CredentialOwnerUserID string                        `json:"credentialOwnerUserId,omitempty"`
	ID                    string                        `json:"id"`
	GitServiceID          string                        `json:"gitServiceId"`
	Repository            string                        `json:"repository"`
	Ref                   string                        `json:"ref"`
	DiscoveryRoot         string                        `json:"discoveryRoot"`
	IncludePaths          []string                      `json:"includePaths,omitempty"`
	ExcludePatterns       []string                      `json:"excludePatterns,omitempty"`
	Scope                 Scope                         `json:"scope"`
	WorkspaceID           string                        `json:"workspaceId,omitempty"`
	OwnerUserID           string                        `json:"ownerUserId,omitempty"`
	Owner                 string                        `json:"owner,omitempty"`
	PollInterval          time.Duration                 `json:"pollInterval"`
	Paused                bool                          `json:"paused"`
	Revision              uint64                        `json:"revision"`
	LastSyncAt            *time.Time                    `json:"lastSyncAt,omitempty"`
	LastSuccessAt         *time.Time                    `json:"lastSuccessAt,omitempty"`
	LastError             string                        `json:"lastError,omitempty"`
}

func (s Source) Validate() error {
	if err := s.validateCredential(); err != nil {
		return err
	}
	if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.GitServiceID) == "" || strings.TrimSpace(s.Repository) == "" || strings.TrimSpace(s.Ref) == "" {
		return ErrInvalid
	}
	if err := s.validateScope(); err != nil {
		return err
	}

	if s.PollInterval < MinimumPollInterval || s.PollInterval > MaximumPollInterval {
		return fmt.Errorf("%w: poll interval must be between %s and %s", ErrInvalid, MinimumPollInterval, MaximumPollInterval)
	}
	if _, err := cleanRelativePath(s.DiscoveryRoot, true); err != nil {
		return err
	}
	for _, include := range s.IncludePaths {
		if _, err := cleanRelativePattern(include); err != nil {
			return err
		}
	}
	for _, exclude := range s.ExcludePatterns {
		if _, err := cleanRelativePattern(exclude); err != nil {
			return err
		}
	}
	return nil
}

type GitReadRequest struct {
	SourceRevision uint64
	Credential     gitconnector.ReadOnlySyncRequest
	SourceID       string
	GitServiceID   string
	Repository     string
	Ref            string
}

type GitSnapshot struct {
	ResolvedCommit string
	CommittedAt    time.Time
	Skills         []GitSkill
}

type GitSkill struct {
	Path    string
	Name    string
	Version string
	Files   []File
}

type File struct {
	Path       string
	Content    []byte
	Executable bool
}

type BindingState string

const (
	BindingActive   BindingState = "active"
	BindingMissing  BindingState = "source_missing"
	BindingDetached BindingState = "detached"
)

type Binding struct {
	SourceID       string       `json:"sourceId"`
	CapabilityID   string       `json:"capabilityId"`
	Path           string       `json:"path"`
	Name           string       `json:"name"`
	State          BindingState `json:"state"`
	ResolvedCommit string       `json:"resolvedCommit,omitempty"`
	BundleSHA256   string       `json:"bundleSha256,omitempty"`
	Version        string       `json:"version,omitempty"`
	UpdatedAt      time.Time    `json:"updatedAt"`
}

type ItemStatus string

const (
	ItemPublished ItemStatus = "published"
	ItemUnchanged ItemStatus = "unchanged"
	ItemFailed    ItemStatus = "failed"
	ItemRemoved   ItemStatus = "removed"
)

type SyncItem struct {
	Path         string     `json:"path"`
	Name         string     `json:"name,omitempty"`
	CapabilityID string     `json:"capabilityId,omitempty"`
	Version      string     `json:"version,omitempty"`
	Status       ItemStatus `json:"status"`
	Reason       string     `json:"reason,omitempty"`
	Error        string     `json:"error,omitempty"`
	Err          error      `json:"-"`
}

type SyncRun struct {
	ID             string     `json:"id"`
	SourceID       string     `json:"sourceId"`
	ResolvedCommit string     `json:"resolvedCommit,omitempty"`
	StartedAt      time.Time  `json:"startedAt"`
	FinishedAt     time.Time  `json:"finishedAt"`
	Items          []SyncItem `json:"items"`
}

func (r SyncRun) HasFailures() bool {
	for _, item := range r.Items {
		if item.Status == ItemFailed {
			return true
		}
	}
	return false
}

func (r SyncRun) Counts() map[ItemStatus]int {
	counts := map[ItemStatus]int{}
	for _, item := range r.Items {
		counts[item.Status]++
	}
	return counts
}

type PublishRequest struct {
	CredentialSource      gitconnector.CredentialSource
	CredentialOwnerUserID string
	Authorize             func(context.Context) error
	SourceID              string
	CapabilityID          string
	Scope                 Scope
	WorkspaceID           string
	OwnerUserID           string
	Owner                 string
	Name                  string
	Version               string
	GitServiceID          string
	Repository            string
	Ref                   string
	ResolvedCommit        string
	CommittedAt           time.Time
	Path                  string
	BundleSHA256          string
	Files                 []File
}

type PublishResult struct {
	CapabilityID string
	Version      string
}

type SaveSourceRequest struct {
	CredentialSource gitconnector.CredentialSource `json:"credentialSource"`
	ID               string                        `json:"id,omitempty"`
	GitServiceID     string                        `json:"gitServiceId"`
	Repository       string                        `json:"repository"`
	Ref              string                        `json:"ref"`
	DiscoveryRoot    string                        `json:"discoveryRoot"`
	IncludePaths     []string                      `json:"includePaths,omitempty"`
	ExcludePatterns  []string                      `json:"excludePatterns,omitempty"`
	Scope            Scope                         `json:"scope"`
	WorkspaceID      string                        `json:"workspaceId,omitempty"`
	Owner            string                        `json:"owner"`
	PollInterval     time.Duration                 `json:"pollInterval"`
	Paused           bool                          `json:"paused"`
	ExpectedRevision uint64                        `json:"expectedRevision"`
}

type Service struct {
	repository  Repository
	coordinator *Coordinator
}

type SourceView struct {
	Source
	CapabilityID string         `json:"capabilityId,omitempty"`
	Type         string         `json:"type"`
	Status       string         `json:"status"`
	StatusLabel  string         `json:"statusLabel"`
	LastSyncedAt *time.Time     `json:"lastSyncedAt,omitempty"`
	LastRun      map[string]int `json:"lastRun,omitempty"`
}

func NewService(repository Repository, coordinator *Coordinator) (*Service, error) {
	if repository == nil || coordinator == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, coordinator: coordinator}, nil
}

func (s *Service) ListSources(ctx context.Context, principal identity.Principal, workspaceID string) ([]Source, error) {
	if workspaceID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrInvalid
	}
	values, err := s.repository.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	filtered := values[:0]
	for _, value := range values {
		if value.Scope == ScopePublic || value.Scope == ScopeWorkspace && value.WorkspaceID == workspaceID {
			filtered = append(filtered, value)
		}
	}
	return filtered, nil
}

func (s *Service) ListSourceViews(ctx context.Context, principal identity.Principal, workspaceID string) ([]SourceView, error) {
	sources, err := s.ListSources(ctx, principal, workspaceID)
	if err != nil {
		return nil, err
	}
	var views []SourceView
	for _, source := range sources {
		runs, _ := s.repository.ListRuns(ctx, source.ID)
		counts := map[string]int{}
		if len(runs) > 0 {
			for status, count := range runs[len(runs)-1].Counts() {
				counts[string(status)] = count
			}
		}
		bindings, _ := s.repository.ListBindings(ctx, source.ID)
		status, label := "ready", "待同步"
		if source.CredentialSource == "" {
			status, label = "authorization_required", "需要重新授权"
		} else if source.LastError != "" {
			status, label = "failed", "同步失败"
		} else if source.LastSuccessAt != nil {
			status, label = "synced", "已同步"
		}
		if len(bindings) == 0 {
			views = append(views, SourceView{Source: source, Type: "git", Status: status, StatusLabel: label, LastSyncedAt: source.LastSyncAt, LastRun: counts})
			continue
		}
		for _, binding := range bindings {
			views = append(views, SourceView{Source: source, CapabilityID: binding.CapabilityID, Type: "git", Status: status, StatusLabel: label, LastSyncedAt: source.LastSyncAt, LastRun: counts})
		}
	}
	return views, nil
}

func (s *Service) SaveSource(ctx context.Context, principal identity.Principal, request SaveSourceRequest) (Source, error) {
	if request.WorkspaceID == "" || !canManageSource(principal, request.Scope, request.WorkspaceID) {
		return Source{}, ErrInvalid
	}
	ownerUserID := principal.SubjectID
	if request.ID != "" {
		existing, err := s.repository.GetSource(ctx, request.ID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Source{}, err
		}
		if err == nil && !canUpdateSource(principal, existing, request.WorkspaceID) {
			return Source{}, ErrInvalid
		}
		if err == nil && existing.OwnerUserID != "" {
			ownerUserID = existing.OwnerUserID
		}
	}
	if strings.TrimSpace(request.ID) == "" {
		request.ID = randomID("source")
	}
	value := Source{CredentialSource: request.CredentialSource, ID: request.ID, GitServiceID: request.GitServiceID, Repository: request.Repository, Ref: request.Ref, DiscoveryRoot: request.DiscoveryRoot, IncludePaths: request.IncludePaths, ExcludePatterns: request.ExcludePatterns, Scope: request.Scope, WorkspaceID: request.WorkspaceID, OwnerUserID: ownerUserID, Owner: strings.TrimSpace(request.Owner), PollInterval: request.PollInterval, Paused: request.Paused}
	if value.Owner == "" {
		value.Owner = principal.DisplayName
	}
	if err := assignCredentialOwner(principal, &value); err != nil {
		return Source{}, err
	}
	return s.repository.SaveSource(ctx, value, request.ExpectedRevision)
}

func canManageSource(principal identity.Principal, scope Scope, workspaceID string) bool {
	return (scope == ScopePublic || scope == ScopeWorkspace) && principal.CanWriteWorkspace(workspaceID)
}

func canReadSource(principal identity.Principal, source Source) bool {
	if source.Scope != ScopePublic && source.Scope != ScopeWorkspace {
		return false
	}
	if source.WorkspaceID == "" {
		return source.Scope == ScopePublic && principal.HasRole(identity.RolePlatformAdmin)
	}
	return principal.CanWriteWorkspace(source.WorkspaceID)
}

func canUpdateSource(principal identity.Principal, source Source, workspaceID string) bool {
	if !canReadSource(principal, source) {
		return false
	}
	return source.WorkspaceID == workspaceID || source.WorkspaceID == "" && principal.CanAccessWorkspace(workspaceID)
}

func (s Source) validateScope() error {
	if s.Scope != ScopePublic && s.Scope != ScopeWorkspace {
		return ErrInvalid
	}
	if s.Scope == ScopeWorkspace && strings.TrimSpace(s.WorkspaceID) == "" {
		return ErrInvalid
	}
	return nil
}

func (s *Service) SyncSources(ctx context.Context, principal identity.Principal, workspaceID string, sourceIDs []string) ([]BatchResult, error) {
	visible, err := s.ListSources(ctx, principal, workspaceID)
	if err != nil {
		return nil, err
	}
	allowed := map[string]struct{}{}
	for _, source := range visible {
		if !canReadSource(principal, source) {
			continue
		}
		allowed[source.ID] = struct{}{}
	}
	if len(sourceIDs) == 0 {
		for id := range allowed {
			sourceIDs = append(sourceIDs, id)
		}
		sort.Strings(sourceIDs)
	}
	for _, id := range sourceIDs {
		if _, ok := allowed[id]; !ok {
			return nil, ErrInvalid
		}
	}
	return s.coordinator.SyncSources(ctx, sourceIDs), nil
}

func sortItems(items []SyncItem) {
	sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
}

func cleanRelativePath(value string, allowRoot bool) (string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" || value == "." {
		if allowRoot {
			return ".", nil
		}
		return "", ErrInvalid
	}
	if strings.HasPrefix(value, "/") || path.Clean(value) == ".." || strings.HasPrefix(path.Clean(value), "../") {
		return "", fmt.Errorf("%w: unsafe relative path %q", ErrInvalid, value)
	}
	return strings.TrimPrefix(path.Clean(value), "./"), nil
}

func cleanRelativePattern(value string) (string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" || strings.HasPrefix(value, "/") || value == ".." || strings.HasPrefix(value, "../") || strings.Contains(value, "/../") {
		return "", fmt.Errorf("%w: unsafe relative pattern %q", ErrInvalid, value)
	}
	return strings.TrimPrefix(value, "./"), nil
}
