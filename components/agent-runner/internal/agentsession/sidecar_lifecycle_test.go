package agentsession

import (
	"context"
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStopSidecarBeforeProcessStartsAndFenceNewAdmission(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	child, finish, err := m.beginSidecarAttempt(t.Context(), "ws", "target")
	if err != nil {
		t.Fatal(err)
	}
	other, finishOther, err := m.beginSidecarAttempt(t.Context(), "ws", "other")
	if err != nil {
		t.Fatal(err)
	}
	defer finishOther(nil)
	stopped := make(chan error, 1)
	go func() { stopped <- m.StopConversationSidecars(t.Context(), "ws", "target") }()
	select {
	case <-child.Done():
	case <-time.After(time.Second):
		t.Fatal("starting sidecar not canceled")
	}
	if _, _, err = m.beginSidecarAttempt(t.Context(), "ws", "target"); err == nil {
		t.Fatal("late sidecar admitted")
	}
	select {
	case <-other.Done():
		t.Fatal("other parent canceled")
	default:
	}
	failure := errors.New("cleanup failed")
	finish(failure)
	if err = <-stopped; !errors.Is(err, failure) {
		t.Fatalf("cleanup result lost: %v", err)
	}
	if err = m.StopConversationSidecars(t.Context(), "ws", "target"); err != nil {
		t.Fatal(err)
	}
}

func TestQuiesceCancelsSidecarAndKeepsMainRunProtection(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	child, finish, err := m.beginSidecarAttempt(t.Context(), "ws", "target")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.CanPurgeConversation(t.Context(), "ws", "target"); err != nil {
		t.Fatal(err)
	}
	go func() { <-child.Done(); finish(nil) }()
	release, err := m.QuiesceConversation(t.Context(), "ws", "target")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = m.beginSidecarAttempt(t.Context(), "ws", "target"); err == nil {
		t.Fatal("quiescence did not fence sidecar")
	}
	release()
	_, done, err := m.beginConversationRun(t.Context(), "ws", "target")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if _, err = m.QuiesceConversation(t.Context(), "ws", "target"); err == nil {
		t.Fatal("active main run accepted")
	}
}

func TestSidecarScopeIndexRecoversMissingMarkerAfterRestart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	input := sidecarInput("residue", "inspect")
	path, _, _, err := m.prepareEphemeralDirectories(input, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{sidecarScopeMarker, sidecarMarker} {
		if err = os.Remove(filepath.Join(path, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err = m.Close(); err != nil {
		t.Fatal(err)
	}
	m, err = newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	if err = m.purgeSidecarRoots(context.Background(), input.WorkspaceID, input.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("indexed residue retained: %v", err)
	}
	if err = m.purgeSidecarRoots(context.Background(), input.WorkspaceID, input.ConversationID); err != nil {
		t.Fatal(err)
	}
}

func TestParentStopTerminatesRunningSidecarAndRemovesHome(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "blocking.py")
	source := strings.Replace(fixture, "count += 1\n    text=p['prompt'][0]['text']", "count += 1\n    text=p['prompt'][0]['text']\n    open(os.environ['SIDECAR_STARTED'],'w').write('cancel\\n')\n    while True:\n      cancelled=json.loads(sys.stdin.readline())\n      if cancelled.get('method')=='session/cancel': break\n    continue", 1)
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(root, "started")
	t.Setenv("SIDECAR_STARTED", started)
	m, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	server := httptest.NewServer(m.Handler())
	defer server.Close()
	done := make(chan struct{})
	go func() { defer close(done); _, _ = doSidecar(t.Context(), server.URL, sidecarInput("live", "inspect")) }()
	waitForDisconnectedRunPrompt(t, started)
	bounded, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err = m.StopConversationSidecars(bounded, "ws-1", "conv-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-bounded.Done():
		t.Fatal("sidecar request still running")
	}
	entries, err := os.ReadDir(filepath.Join(root, ".agent-sidecars"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("home remains: %v %v", entries, err)
	}
}

func TestScopeReservationRestartBeforeDirectoryCreation(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	input := sidecarInput("interrupted-reservation", "inspect")
	if err = m.reserveSidecarScope(input); err != nil {
		t.Fatal(err)
	}
	root, _, _, err := m.prepareEphemeralDirectories(input, "")
	if err != nil {
		t.Fatalf("interrupted reservation blocks same request: %v", err)
	}
	if _, _, _, err = m.prepareEphemeralDirectories(input, ""); err == nil {
		t.Fatal("duplicate directory accepted")
	}
	if _, err = m.indexedSidecarScope(filepath.Base(root)); err != nil {
		t.Fatalf("collision removed original scope: %v", err)
	}
	if err = m.StopConversationSidecars(t.Context(), input.WorkspaceID, input.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("parent did not clean orphaned indexed root")
	}
}

func TestParentStopRetriesScopeDeletionFailureWithoutLiveAttempt(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("permission injection requires unprivileged user")
	}
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	input := sidecarInput("cleanup-failure", "inspect")
	path, _, _, err := m.prepareEphemeralDirectories(input, "")
	if err != nil {
		t.Fatal(err)
	}
	scopes := filepath.Join(m.cfg.Root, ".agent-sidecar-scopes")
	if err = os.Chmod(scopes, 0500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(scopes, 0700) }()
	if err = m.StopConversationSidecars(t.Context(), input.WorkspaceID, input.ConversationID); err == nil {
		t.Fatal("scope cleanup failure reported success")
	}
	if err = os.Chmod(scopes, 0700); err != nil {
		t.Fatal(err)
	}
	if err = m.StopConversationSidecars(t.Context(), input.WorkspaceID, input.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root retained: %v", err)
	}
	if _, err = m.indexedSidecarScope(filepath.Base(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scope retained: %v", err)
	}
}

func TestConcurrentParentStopCleansResidueIdempotently(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	input := sidecarInput("duplicate-parent-stop", "inspect")
	if _, _, _, err = m.prepareEphemeralDirectories(input, ""); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- m.StopConversationSidecars(t.Context(), input.WorkspaceID, input.ConversationID) }()
	}
	for range 2 {
		if err = <-results; err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewConversationConfigurationProbeDoesNotBypassRealParentAuthority(t *testing.T) {
	m := thinkingManager(t, thoughtFixture())
	denied := errors.New("parent archived or missing")
	m.cfg.AuthorizeConversation = func(context.Context, string, string) error { return denied }
	input := native.ConfigurationRequest{WorkspaceID: "ws-1", ConversationID: "configuration-new", RequestID: "probe-new", RuntimeID: "codex", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}}
	if _, err := m.ReadConfiguration(t.Context(), input); err != nil {
		t.Fatalf("new conversation configuration blocked: %v", err)
	}
	input.ConversationID = "archived-conversation"
	if _, err := m.ReadConfiguration(t.Context(), input); !errors.Is(err, denied) {
		t.Fatalf("archived parent configuration admitted: %v", err)
	}
	sidecar := sidecarInput("prefix-does-not-authorize-prompt", "inspect")
	sidecar.ConversationID = "configuration-new"
	events := serveSidecar(t, m.Handler(), sidecar)
	if len(events) != 1 || events[0].ErrorCode != "sidecar_start_failed" {
		t.Fatalf("prefix bypassed Prompt authority: %+v", events)
	}
}

func TestSameRequestRetryWaitsForOldScopeCleanup(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	input := sidecarInput("retry-during-cleanup", "inspect")
	old, _, _, err := m.prepareEphemeralDirectories(input, "")
	if err != nil {
		t.Fatal(err)
	}
	// 固定旧清理的目录已删除、索引尚未删除窗口；重试必须等待整个临界区结束。
	m.sidecarCleanupMu.Lock()
	if err = os.RemoveAll(old); err != nil {
		m.sidecarCleanupMu.Unlock()
		t.Fatal(err)
	}
	started, result := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, _, _, createErr := m.prepareEphemeralDirectories(input, "")
		result <- createErr
	}()
	<-started
	select {
	case err = <-result:
		m.sidecarCleanupMu.Unlock()
		t.Fatalf("retry entered old cleanup interval: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	err = m.removeSidecarScope(filepath.Base(old))
	m.sidecarCleanupMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = <-result; err != nil {
		t.Fatal(err)
	}
	if _, err = m.indexedSidecarScope(filepath.Base(old)); err != nil {
		t.Fatalf("new request lost ownership index: %v", err)
	}
	if err = m.removeSidecarRoot(old); err != nil {
		t.Fatal(err)
	}
}
