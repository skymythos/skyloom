package skillsync

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
)

type BatchResult struct {
	SourceID string  `json:"sourceId"`
	Run      SyncRun `json:"run"`
	Error    string  `json:"error,omitempty"`
	Err      error   `json:"-"`
}

// Coordinator is the Git synchronization module. Source-level read and
// persistence failures are returned; skill-level validation or publication
// failures are isolated in SyncItem so one bad skill never blocks its peers.
type Coordinator struct {
	repository Repository
	git        GitReader
	publisher  Publisher
	now        func() time.Time
	newID      func(string) string

	mu      sync.Mutex
	running map[string]struct{}
}

func NewCoordinator(repository Repository, git GitReader, publisher Publisher) (*Coordinator, error) {
	if repository == nil || git == nil || publisher == nil {
		return nil, ErrInvalid
	}
	return &Coordinator{
		repository: repository,
		git:        git,
		publisher:  publisher,
		now:        time.Now,
		newID:      randomID,
		running:    map[string]struct{}{},
	}, nil
}

func (c *Coordinator) SyncSource(ctx context.Context, sourceID string) (SyncRun, error) {
	return c.sync(ctx, sourceID, "")
}

// SyncSkill manually synchronizes one repository-relative Skill path. It does
// not infer removal state for any other binding in the source.
func (c *Coordinator) SyncSkill(ctx context.Context, sourceID, skillPath string) (SyncRun, error) {
	clean, err := cleanRelativePath(skillPath, false)
	if err != nil {
		return SyncRun{}, err
	}
	return c.sync(ctx, sourceID, clean)
}

// SyncSources is deliberately best-effort: each source gets its own result and
// an overlapping or unreadable source cannot block later sources in the batch.
func (c *Coordinator) SyncSources(ctx context.Context, sourceIDs []string) []BatchResult {
	results := make([]BatchResult, 0, len(sourceIDs))
	for _, sourceID := range sourceIDs {
		run, err := c.SyncSource(ctx, sourceID)
		result := BatchResult{SourceID: sourceID, Run: run, Err: err}
		if err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
	}
	return results
}

func (c *Coordinator) sync(ctx context.Context, sourceID, onlyPath string) (run SyncRun, finalErr error) {
	if strings.TrimSpace(sourceID) == "" {
		return SyncRun{}, ErrInvalid
	}
	if !c.acquire(sourceID) {
		return SyncRun{}, ErrSyncInProgress
	}
	defer c.release(sourceID)

	source, err := c.repository.GetSource(ctx, sourceID)
	if err != nil {
		return SyncRun{}, err
	}
	if source.Paused {
		return SyncRun{}, ErrAuthorizationRequired
	}
	if err = source.Validate(); err != nil {
		return SyncRun{}, err
	}
	started := c.now().UTC()
	run = SyncRun{ID: c.newID("sync"), SourceID: source.ID, StartedAt: started, Items: []SyncItem{}}
	bindings, err := c.repository.ListBindings(ctx, source.ID)
	if err != nil {
		return run, err
	}
	grant, err := c.git.Prepare(ctx, source.readRequest())
	if err == nil {
		err = c.authorizeRun(ctx, source, grant)
	}
	var snapshot GitSnapshot
	if err == nil {
		snapshot, err = c.git.Read(ctx, grant)
	}
	if err != nil {
		finished := c.now().UTC()
		run.FinishedAt = finished
		source.LastSyncAt, source.LastError = &finished, err.Error()
		if commitErr := c.repository.CommitSync(ctx, source, bindings, run, source.Revision); commitErr != nil {
			return run, errors.Join(err, commitErr)
		}
		return run, err
	}
	if err = validateSnapshot(snapshot); err != nil {
		finished := c.now().UTC()
		run.FinishedAt = finished
		source.LastSyncAt, source.LastError = &finished, err.Error()
		if commitErr := c.repository.CommitSync(ctx, source, bindings, run, source.Revision); commitErr != nil {
			return run, errors.Join(err, commitErr)
		}
		return run, err
	}
	if err := c.authorizeRun(ctx, source, grant); err != nil {
		return run, err
	}
	run.ResolvedCommit = snapshot.ResolvedCommit

	all, selected, err := discover(source, snapshot)
	if err != nil {
		return run, err
	}
	if onlyPath != "" {
		candidate, exists := all[onlyPath]
		selected = map[string]GitSkill{}
		if exists && source.selects(onlyPath) {
			selected[onlyPath] = candidate
		}
	}

	byPath := make(map[string]Binding, len(bindings))
	for _, binding := range bindings {
		byPath[binding.Path] = binding
	}

	paths := make([]string, 0, len(selected))
	for skillPath := range selected {
		if onlyPath == "" || skillPath == onlyPath {
			paths = append(paths, skillPath)
		}
	}
	sort.Strings(paths)
	for _, skillPath := range paths {
		skill := selected[skillPath]
		binding, exists := byPath[skillPath]
		item, updated, update := c.syncCandidate(ctx, source, grant, snapshot, skill, binding, exists)
		run.Items = append(run.Items, item)
		if update {
			byPath[skillPath] = updated
		}
	}

	for skillPath, binding := range byPath {
		if _, selectedNow := selected[skillPath]; selectedNow {
			continue
		}
		if onlyPath != "" && skillPath != onlyPath {
			continue
		}
		state, reason := BindingMissing, "source path no longer exists"
		if _, stillExists := all[skillPath]; stillExists {
			state, reason = BindingDetached, "source path is outside the discovery selection"
		}
		if binding.State == state {
			continue
		}
		binding.State, binding.UpdatedAt = state, c.now().UTC()
		byPath[skillPath] = binding
		run.Items = append(run.Items, SyncItem{Path: skillPath, Name: binding.Name, CapabilityID: binding.CapabilityID, Version: binding.Version, Status: ItemRemoved, Reason: reason})
	}

	bindings = bindingsFromMap(byPath)
	sortItems(run.Items)
	finished := c.now().UTC()
	run.FinishedAt = finished
	source.LastSyncAt = &finished
	if run.HasFailures() {
		source.LastError = "one or more skills failed to save"
	} else {
		source.LastError = ""
		source.LastSuccessAt = &finished
	}
	if err = c.repository.CommitSync(ctx, source, bindings, run, source.Revision); err != nil {
		return run, err
	}
	return run, nil
}

func (c *Coordinator) syncCandidate(ctx context.Context, source Source, grant GitReadRequest, snapshot GitSnapshot, skill GitSkill, binding Binding, exists bool) (SyncItem, Binding, bool) {
	digest, err := digestFiles(skill.Files)
	if err != nil {
		return failedItem(skill, err), binding, false
	}
	version := capabilityregistry.SavedSnapshotVersion(digest)
	capabilityID := binding.CapabilityID
	if !exists {
		capabilityID = capabilityIDFor(source.ID, skill.Path)
	}
	item := SyncItem{Path: skill.Path, Name: skill.Name, CapabilityID: capabilityID, Version: version}
	if unchanged, updated, update, matched := c.unchangedCandidate(snapshot, binding, exists, digest, item); matched {
		return unchanged, updated, update
	}

	if err := c.authorizeRun(ctx, source, grant); err != nil {
		return failedItem(skill, err), binding, false
	}
	result, err := c.publisher.Publish(ctx, PublishRequest{
		CredentialSource: source.CredentialSource, CredentialOwnerUserID: source.CredentialOwnerUserID,
		Authorize: func(ctx context.Context) error { return c.authorizeRun(ctx, source, grant) },
		SourceID:  source.ID, CapabilityID: capabilityID, Scope: source.Scope, WorkspaceID: source.WorkspaceID, OwnerUserID: source.OwnerUserID,
		Name: skill.Name, Version: version, Owner: source.Owner, GitServiceID: source.GitServiceID, Repository: source.Repository,
		Ref: source.Ref, ResolvedCommit: snapshot.ResolvedCommit, CommittedAt: snapshot.CommittedAt,
		Path: skill.Path, BundleSHA256: digest, Files: cloneFiles(skill.Files),
	})
	if err != nil {
		item.Status, item.Error, item.Err = ItemFailed, err.Error(), err
		return item, binding, false
	}
	if result.CapabilityID != "" {
		capabilityID, item.CapabilityID = result.CapabilityID, result.CapabilityID
	}
	if result.Version != "" {
		version, item.Version = result.Version, result.Version
	}
	updated := Binding{SourceID: source.ID, CapabilityID: capabilityID, Path: skill.Path, Name: skill.Name, State: BindingActive, ResolvedCommit: snapshot.ResolvedCommit, BundleSHA256: digest, Version: version, UpdatedAt: c.now().UTC()}
	item.Status = ItemPublished
	return item, updated, true
}

func (c *Coordinator) acquire(sourceID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.running[sourceID]; exists {
		return false
	}
	c.running[sourceID] = struct{}{}
	return true
}

func (c *Coordinator) release(sourceID string) {
	c.mu.Lock()
	delete(c.running, sourceID)
	c.mu.Unlock()
}

func discover(source Source, snapshot GitSnapshot) (map[string]GitSkill, map[string]GitSkill, error) {
	all := make(map[string]GitSkill, len(snapshot.Skills))
	selected := make(map[string]GitSkill)
	for _, skill := range snapshot.Skills {
		clean, err := cleanRelativePath(skill.Path, false)
		if err != nil || strings.TrimSpace(skill.Name) == "" {
			return nil, nil, fmt.Errorf("%w: invalid discovered skill", ErrInvalid)
		}
		if _, duplicate := all[clean]; duplicate {
			return nil, nil, fmt.Errorf("%w: duplicate discovered skill path %q", ErrInvalid, clean)
		}
		skill.Path = clean
		all[clean] = skill
		if source.selects(clean) {
			selected[clean] = skill
		}
	}
	return all, selected, nil
}

func (s Source) selects(skillPath string) bool {
	root, _ := cleanRelativePath(s.DiscoveryRoot, true)
	if root != "." && skillPath != root && !strings.HasPrefix(skillPath, root+"/") {
		return false
	}
	if len(s.IncludePaths) > 0 {
		included := false
		for _, pattern := range s.IncludePaths {
			if matchesPath(pattern, skillPath) {
				included = true
				break
			}
		}
		if !included {
			return false
		}
	}
	for _, pattern := range s.ExcludePatterns {
		if matchesPath(pattern, skillPath) {
			return false
		}
	}
	return true
}

func matchesPath(pattern, candidate string) bool {
	pattern, err := cleanRelativePattern(pattern)
	if err != nil {
		return false
	}
	if !strings.ContainsAny(pattern, "*?[") {
		return candidate == pattern || strings.HasPrefix(candidate, strings.TrimSuffix(pattern, "/")+"/")
	}
	if strings.Contains(pattern, "**") {
		expression := regexp.QuoteMeta(pattern)
		expression = strings.ReplaceAll(expression, `\*\*`, `.*`)
		expression = strings.ReplaceAll(expression, `\*`, `[^/]*`)
		expression = strings.ReplaceAll(expression, `\?`, `[^/]`)
		matched, _ := regexp.MatchString("^"+expression+"$", candidate)
		return matched
	}
	matched, _ := path.Match(pattern, candidate)
	return matched
}

func validateSnapshot(snapshot GitSnapshot) error {
	sha := strings.ToLower(strings.TrimSpace(snapshot.ResolvedCommit))
	if !regexp.MustCompile(`^[0-9a-f]{7,64}$`).MatchString(sha) || snapshot.CommittedAt.IsZero() {
		return fmt.Errorf("%w: incomplete Git snapshot", ErrInvalid)
	}
	return nil
}

func digestFiles(files []File) (string, error) {
	if len(files) == 0 {
		return "", fmt.Errorf("%w: empty skill tree", ErrInvalid)
	}
	copy := cloneFiles(files)
	sort.Slice(copy, func(i, j int) bool { return copy[i].Path < copy[j].Path })
	hash := sha256.New()
	seen := map[string]struct{}{}
	for _, file := range copy {
		clean, err := cleanRelativePath(file.Path, false)
		if err != nil {
			return "", err
		}
		if _, duplicate := seen[clean]; duplicate {
			return "", fmt.Errorf("%w: duplicate file path %q", ErrInvalid, clean)
		}
		seen[clean] = struct{}{}
		mode := byte(0)
		if file.Executable {
			mode = 1
		}
		_, _ = hash.Write([]byte(clean))
		_, _ = hash.Write([]byte{0, mode, 0})
		_, _ = hash.Write(file.Content)
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func bindingsFromMap(values map[string]Binding) []Binding {
	result := make([]Binding, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result
}

func failedItem(skill GitSkill, err error) SyncItem {
	return SyncItem{Path: skill.Path, Name: skill.Name, Status: ItemFailed, Error: err.Error(), Err: err}
}

func cloneFiles(files []File) []File {
	result := make([]File, len(files))
	for index, file := range files {
		result[index] = file
		result[index].Content = append([]byte(nil), file.Content...)
	}
	return result
}

func capabilityIDFor(sourceID, skillPath string) string {
	digest := sha256.Sum256([]byte(sourceID + "\x00" + skillPath))
	return "skill_" + hex.EncodeToString(digest[:16])
}

func randomID(prefix string) string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		stamp := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", prefix, time.Now().UnixNano())))
		copy(value[:], stamp[:])
	}
	return prefix + "_" + hex.EncodeToString(value[:])
}

func (c *Coordinator) unchangedCandidate(snapshot GitSnapshot, binding Binding, exists bool, digest string, item SyncItem) (SyncItem, Binding, bool, bool) {
	if !exists || binding.State != BindingActive {
		return item, binding, false, false
	}
	item.Version = binding.Version
	if binding.Path == item.Path && binding.ResolvedCommit == snapshot.ResolvedCommit {
		item.Status = ItemUnchanged
		return item, binding, false, true
	}
	if binding.BundleSHA256 == digest {
		binding.ResolvedCommit, binding.UpdatedAt = snapshot.ResolvedCommit, c.now().UTC()
		item.Status = ItemUnchanged
		return item, binding, true, true
	}
	return item, binding, false, false
}
