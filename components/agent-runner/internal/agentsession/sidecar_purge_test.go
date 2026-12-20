package agentsession

import (
	"context"
	"errors"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPurgeConversationRemovesScopedSidecarResidueOnly(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	scopes := []sidecarScope{{WorkspaceID: "workspace", ConversationID: "target", RequestID: "request"}, {WorkspaceID: "workspace", ConversationID: "other", RequestID: "request"}}
	for _, scope := range scopes {
		path := filepath.Join(m.cfg.Root, ".agent-sidecars", scope.directory())
		if err = os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err = writeSidecarScope(path, agentbotv1.SidecarRunRequest{WorkspaceID: scope.WorkspaceID, ConversationID: scope.ConversationID, RequestID: scope.RequestID}); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(path, "private-history"), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	release, err := m.QuiesceConversation(t.Context(), "workspace", "target")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = m.PurgeConversation(t.Context(), "workspace", "target"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(m.cfg.Root, ".agent-sidecars", scopes[0].directory())); !os.IsNotExist(err) {
		t.Fatalf("residue retained %v", err)
	}
	if _, err = os.Stat(filepath.Join(m.cfg.Root, ".agent-sidecars", scopes[1].directory(), "private-history")); err != nil {
		t.Fatalf("other sidecar deleted %v", err)
	}
}
func TestPurgeConversationPreservesUnknownLegacySidecarWithoutBlockingParent(t *testing.T) {
	t.Parallel()
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "owner", Generation: 1, Commands: map[string][]string{"codex": {"unused"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	unknown := filepath.Join(m.cfg.Root, ".agent-sidecars", strings.Repeat("a", 64))
	if err = os.Mkdir(unknown, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(unknown, "private-history"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.CanPurgeConversation(t.Context(), "workspace", "target"); err != nil {
		t.Fatalf("unknown legacy residue blocks unrelated parent: %v", err)
	}
	if _, err = os.Stat(filepath.Join(unknown, "private-history")); err != nil {
		t.Fatalf("unknown files touched %v", err)
	}
}
func TestLateSidecarAndNativeRunRequirePersistentConversationAuthority(t *testing.T) {
	denied := errors.New("parent was purged")
	m, err := newTestManager(Config{Root: t.TempDir(), OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"unused"}}, AuthorizeConversation: func(context.Context, string, string) error { return denied }})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	events := serveSidecar(t, m.Handler(), sidecarInput("late-request", "old private history"))
	if events[len(events)-1].ErrorCode != "sidecar_start_failed" {
		t.Fatalf("late sidecar %#v", events)
	}
	_, _, _, err = m.reserveRunWorkspace(t.Context(), agentbotv1.RunRequest{WorkspaceID: "workspace", ConversationID: "conversation"})
	if !errors.Is(err, denied) {
		t.Fatalf("late native %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(m.cfg.Root, ".agent-sidecars"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("late sidecar created files %v %v", entries, err)
	}
}
