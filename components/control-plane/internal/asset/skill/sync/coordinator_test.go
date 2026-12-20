package skillsync_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillsynctest"
)

func TestSyncSourceIsolatesSkillFailureAndGeneratesVersion(t *testing.T) {
	t.Parallel()
	repository, source := testRepository(t)
	reader := &fakeGitReader{snapshots: map[string]skillsync.GitSnapshot{
		source.ID: snapshot("abcdef1234567890", skill("skills/good", "good", ""), skill("skills/bad", "bad", "1.2.3")),
	}}
	versionConflict := errors.New("release version conflict")
	publisher := &fakePublisher{failNames: map[string]error{"bad": versionConflict}}
	coordinator := testCoordinator(t, repository, reader, publisher)

	run, err := coordinator.SyncSource(context.Background(), source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Items) != 2 || run.Items[0].Name != "bad" || run.Items[0].Status != skillsync.ItemFailed || !errors.Is(run.Items[0].Err, versionConflict) {
		t.Fatalf("failed item = %#v", run.Items)
	}
	if run.Items[1].Name != "good" || run.Items[1].Status != skillsync.ItemPublished || !strings.HasPrefix(run.Items[1].Version, "0.0.0-saved.") {
		t.Fatalf("published item = %#v", run.Items[1])
	}
	bindings, _ := repository.ListBindings(context.Background(), source.ID)
	if len(bindings) != 1 || bindings[0].Name != "good" || bindings[0].State != skillsync.BindingActive {
		t.Fatalf("bindings = %#v, want only successfully published skill", bindings)
	}
	stored, _ := repository.GetSource(context.Background(), source.ID)
	if stored.LastError == "" || stored.LastSuccessAt != nil {
		t.Fatalf("source status = %#v, want partial failure", stored)
	}
}

func TestSyncSourcesContinuesAfterSourceReadFailure(t *testing.T) {
	t.Parallel()
	repository, first := testRepository(t)
	second := first
	second.ID = "source-two"
	if _, err := repository.SaveSource(context.Background(), second, 0); err != nil {
		t.Fatal(err)
	}
	readFailure := errors.New("git unavailable")
	reader := &fakeGitReader{
		snapshots: map[string]skillsync.GitSnapshot{second.ID: snapshot("1234567890abcdef", skill("skills/ok", "ok", "1.0.0"))},
		failures:  map[string]error{first.ID: readFailure},
	}
	publisher := &fakePublisher{}
	coordinator := testCoordinator(t, repository, reader, publisher)

	results := coordinator.SyncSources(context.Background(), []string{first.ID, second.ID})
	if len(results) != 2 || !errors.Is(results[0].Err, readFailure) || results[1].Err != nil {
		t.Fatalf("SyncSources() = %#v", results)
	}
	if len(results[1].Run.Items) != 1 || results[1].Run.Items[0].Status != skillsync.ItemPublished {
		t.Fatalf("second source run = %#v", results[1].Run)
	}
}

func TestSyncSourceIsIdempotentByCommitPathAndBundle(t *testing.T) {
	t.Parallel()
	repository, source := testRepository(t)
	reader := &fakeGitReader{snapshots: map[string]skillsync.GitSnapshot{
		source.ID: snapshot("aaaaaaaa11111111", skill("skills/review", "review", "1.0.0")),
	}}
	publisher := &fakePublisher{}
	coordinator := testCoordinator(t, repository, reader, publisher)

	first, err := coordinator.SyncSource(context.Background(), source.ID)
	if err != nil || first.Items[0].Status != skillsync.ItemPublished {
		t.Fatalf("first sync = %#v, %v", first, err)
	}
	second, err := coordinator.SyncSource(context.Background(), source.ID)
	if err != nil || second.Items[0].Status != skillsync.ItemUnchanged || publisher.CallCount() != 1 {
		t.Fatalf("same commit sync = %#v, %v, calls=%d", second, err, publisher.CallCount())
	}

	reader.mu.Lock()
	reader.snapshots[source.ID] = snapshot("bbbbbbbb22222222", skill("skills/review", "review", "1.0.0"))
	reader.mu.Unlock()
	third, err := coordinator.SyncSource(context.Background(), source.ID)
	if err != nil || third.Items[0].Status != skillsync.ItemUnchanged || publisher.CallCount() != 1 {
		t.Fatalf("same bundle sync = %#v, %v, calls=%d", third, err, publisher.CallCount())
	}
	bindings, _ := repository.ListBindings(context.Background(), source.ID)
	if bindings[0].ResolvedCommit != "bbbbbbbb22222222" {
		t.Fatalf("binding commit = %q", bindings[0].ResolvedCommit)
	}
}

func TestSyncSourceRejectsOverlapForSameSource(t *testing.T) {
	t.Parallel()
	repository, source := testRepository(t)
	entered, release := make(chan struct{}), make(chan struct{})
	reader := &blockingGitReader{snapshot: snapshot("abcdef1234567890", skill("skills/ok", "ok", "1.0.0")), entered: entered, release: release}
	coordinator := testCoordinator(t, repository, reader, &fakePublisher{})
	firstDone := make(chan error, 1)
	go func() {
		_, err := coordinator.SyncSource(context.Background(), source.ID)
		firstDone <- err
	}()
	<-entered
	if _, err := coordinator.SyncSource(context.Background(), source.ID); !errors.Is(err, skillsync.ErrSyncInProgress) {
		t.Fatalf("overlapping SyncSource error = %v", err)
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
}

func TestSyncSourceMarksMissingAndDetachedWithoutDeletingHistory(t *testing.T) {
	t.Parallel()
	repository, source := testRepository(t)
	reader := &fakeGitReader{snapshots: map[string]skillsync.GitSnapshot{
		source.ID: snapshot("aaaaaaaa11111111",
			skill("skills/active", "active", "1.0.0"),
			skill("skills/detached", "detached", "1.0.0"),
			skill("skills/missing", "missing", "1.0.0")),
	}}
	publisher := &fakePublisher{}
	coordinator := testCoordinator(t, repository, reader, publisher)
	if _, err := coordinator.SyncSource(context.Background(), source.ID); err != nil {
		t.Fatal(err)
	}

	originalBindings, err := repository.ListBindings(context.Background(), source.ID)
	if err != nil {
		t.Fatal(err)
	}
	originalVersions := map[string]string{}
	for _, binding := range originalBindings {
		originalVersions[binding.Name] = binding.Version
	}

	updated, _ := repository.GetSource(context.Background(), source.ID)
	updated.ExcludePatterns = []string{"skills/detached"}
	if _, err := repository.SaveSource(context.Background(), updated, updated.Revision); err != nil {
		t.Fatal(err)
	}
	reader.mu.Lock()
	reader.snapshots[source.ID] = snapshot("bbbbbbbb22222222",
		skill("skills/active", "active", "1.0.0"),
		skill("skills/detached", "detached", "1.0.0"))
	reader.mu.Unlock()

	run, err := coordinator.SyncSource(context.Background(), source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Counts()[skillsync.ItemRemoved] != 2 || publisher.CallCount() != 3 {
		t.Fatalf("second run = %#v, publish calls=%d", run, publisher.CallCount())
	}
	bindings, _ := repository.ListBindings(context.Background(), source.ID)
	states := map[string]skillsync.BindingState{}
	versions := map[string]string{}
	for _, binding := range bindings {
		states[binding.Name], versions[binding.Name] = binding.State, binding.Version
	}
	if states["active"] != skillsync.BindingActive || states["detached"] != skillsync.BindingDetached || states["missing"] != skillsync.BindingMissing {
		t.Fatalf("binding states = %#v", states)
	}
	if versions["detached"] != originalVersions["detached"] || versions["missing"] != originalVersions["missing"] {
		t.Fatalf("historical versions were not retained: %#v", versions)
	}
}

func TestSourceValidationAndDiscoveryPatterns(t *testing.T) {
	t.Parallel()
	source := testSource()
	for _, interval := range []time.Duration{skillsync.MinimumPollInterval, skillsync.MaximumPollInterval} {
		source.PollInterval = interval
		if err := source.Validate(); err != nil {
			t.Fatalf("Validate(%s) = %v", interval, err)
		}
	}
	for _, interval := range []time.Duration{skillsync.MinimumPollInterval - time.Second, skillsync.MaximumPollInterval + time.Second} {
		source.PollInterval = interval
		if !errors.Is(source.Validate(), skillsync.ErrInvalid) {
			t.Fatalf("Validate(%s) should reject schedule", interval)
		}
	}
	source = testSource()
	source.DiscoveryRoot = "skills"
	source.IncludePaths = []string{"skills/**"}
	source.ExcludePatterns = []string{"skills/examples/**"}
	if !skillsync.SourceSelects(source, "skills/team/review") || skillsync.SourceSelects(source, "skills/examples/demo") || skillsync.SourceSelects(source, "other/review") {
		t.Fatalf("source filters did not enforce discovery/include/exclude")
	}
}

func testRepository(t *testing.T) (*skillsynctest.MemoryRepository, skillsync.Source) {
	t.Helper()
	repository := skillsynctest.NewMemoryRepository()
	source, err := repository.SaveSource(context.Background(), testSource(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return repository, source
}

func testSource() skillsync.Source {
	return skillsync.Source{CredentialSource: "anonymous", ID: "source-one", GitServiceID: "github", Repository: "org/repo", Ref: "main", DiscoveryRoot: "skills", Scope: skillsync.ScopePublic, PollInterval: 15 * time.Minute}
}

func testCoordinator(t *testing.T, repository skillsync.Repository, reader skillsync.GitReader, publisher skillsync.Publisher) *skillsync.Coordinator {
	t.Helper()
	coordinator, err := skillsync.NewCoordinator(repository, reader, publisher)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 8, 11, 1, 2, 3, 0, time.UTC)
	sequence := 0
	skillsync.SetCoordinatorTestClock(coordinator, func() time.Time { return clock }, func(prefix string) string {
		sequence++
		return prefix + "-test-" + string(rune('0'+sequence))
	})
	return coordinator
}

func snapshot(commit string, skills ...skillsync.GitSkill) skillsync.GitSnapshot {
	return skillsync.GitSnapshot{ResolvedCommit: commit, CommittedAt: time.Date(2026, 8, 11, 1, 2, 3, 0, time.UTC), Skills: skills}
}

func skill(skillPath, name, version string) skillsync.GitSkill {
	return skillsync.GitSkill{Path: skillPath, Name: name, Version: version, Files: []skillsync.File{{Path: "SKILL.md", Content: []byte("---\nname: " + name + "\n---\n")}}}
}

type fakeGitReader struct {
	mu        sync.Mutex
	snapshots map[string]skillsync.GitSnapshot
	failures  map[string]error
}

func (r *fakeGitReader) Read(_ context.Context, request skillsync.GitReadRequest) (skillsync.GitSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.failures[request.SourceID]; err != nil {
		return skillsync.GitSnapshot{}, err
	}
	value, exists := r.snapshots[request.SourceID]
	if !exists {
		return skillsync.GitSnapshot{}, errors.New("snapshot not configured")
	}
	return value, nil
}

type blockingGitReader struct {
	snapshot skillsync.GitSnapshot
	entered  chan struct{}
	release  chan struct{}
}

func (r *blockingGitReader) Read(context.Context, skillsync.GitReadRequest) (skillsync.GitSnapshot, error) {
	close(r.entered)
	<-r.release
	return r.snapshot, nil
}

type fakePublisher struct {
	mu        sync.Mutex
	requests  []skillsync.PublishRequest
	failNames map[string]error
}

func (p *fakePublisher) Publish(_ context.Context, request skillsync.PublishRequest) (skillsync.PublishResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, request)
	if err := p.failNames[request.Name]; err != nil {
		return skillsync.PublishResult{}, err
	}
	return skillsync.PublishResult{CapabilityID: request.CapabilityID, Version: request.Version}, nil
}

func (p *fakePublisher) CallCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func (r *fakeGitReader) Prepare(_ context.Context, request skillsync.GitReadRequest) (skillsync.GitReadRequest, error) {
	return request, nil
}
func (r *fakeGitReader) Authorize(context.Context, skillsync.GitReadRequest) error { return nil }
func (r *blockingGitReader) Prepare(_ context.Context, request skillsync.GitReadRequest) (skillsync.GitReadRequest, error) {
	return request, nil
}
func (r *blockingGitReader) Authorize(context.Context, skillsync.GitReadRequest) error { return nil }
