package conversationpg_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
)

func TestMemoryStoreConcurrentTurnAdmissionAndS3LargePayloadOffload(t *testing.T) {
	t.Parallel()

	blobs := transcriptstore.NewMemoryBlobSink()
	store := conversationpg.NewMemoryStore(blobs)

	conv := conversationpg.Conversation{
		UserID: "u-1", WorkspaceID: "ws-1", ID: "c-1", Document: json.RawMessage(`{"title":"hello"}`),
	}
	if err := store.UpsertConversation(t.Context(), conv); err != nil {
		t.Fatalf("UpsertConversation: %v", err)
	}

	// Concurrent turn admission across replicas: exactly 1 succeeds, others get ErrTurnActive.
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			err := store.AdmitTurn(t.Context(), conversationpg.Turn{
				UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-1",
				ID: "t-" + string(rune('a'+idx)), Status: "running",
			})
			if err == nil {
				admitted.Add(1)
			} else if !errors.Is(err, conversationpg.ErrTurnActive) {
				t.Errorf("unexpected turn admission error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if admitted.Load() != 1 {
		t.Fatalf("expected exactly 1 active turn admitted, got %d", admitted.Load())
	}

	// Large >64KiB message payload must offload to S3 and transparently hydrate on read.
	hugeText := strings.Repeat("x", 80*1024)
	largeDoc, _ := json.Marshal(map[string]string{"text": hugeText})
	if err := store.UpsertMessage(t.Context(), conversationpg.Message{
		UserID: "u-1", ID: "m-big", ConversationID: "c-1", Ordinal: 1, Document: largeDoc,
	}); err != nil {
		t.Fatalf("UpsertMessage large: %v", err)
	}
	msgs, err := store.ListMessages(t.Context(), "u-1", "c-1")
	if err != nil || len(msgs) != 1 || msgs[0].BlobKey == "" || !strings.Contains(string(msgs[0].Document), hugeText) {
		t.Fatalf("expected S3 offload & transparent hydration, got len=%d blobKey=%q err=%v", len(msgs), msgs[0].BlobKey, err)
	}
}

func TestArtifactServiceQuotaIsolationAndPersonalCredsRotation(t *testing.T) {
	t.Parallel()

	artifacts := conversationpg.NewArtifactService(transcriptstore.NewMemoryBlobSink(), 1024)
	meta, err := artifacts.Put(t.Context(), "u-1", "ws-1", "inputs", "docs/spec.pdf", "application/pdf", bytes.Repeat([]byte("a"), 600))
	if err != nil || meta.SizeBytes != 600 {
		t.Fatalf("Put artifact = (%+v, %v)", meta, err)
	}
	if _, got, err := artifacts.Get(t.Context(), "u-1", "ws-1", "inputs", "docs/spec.pdf"); err != nil || len(got) != 600 {
		t.Fatalf("Get artifact len=%d err=%v", len(got), err)
	}
	listed, err := artifacts.List("u-1", "ws-1", "inputs")
	if err != nil || len(listed) != 1 || listed[0].RelPath != "docs/spec.pdf" {
		t.Fatalf("List artifacts = (%+v, %v)", listed, err)
	}
	// Cross-user read fails closed.
	if _, _, err := artifacts.Get(t.Context(), "u-2", "ws-1", "inputs", "docs/spec.pdf"); !errors.Is(err, conversationpg.ErrNotFound) {
		t.Fatalf("cross-user Get must fail, got %v", err)
	}
	// Path traversal rejected.
	if _, err := artifacts.Put(t.Context(), "u-1", "ws-1", "inputs", "../escape.txt", "", []byte("x")); !errors.Is(err, conversationpg.ErrInvalid) {
		t.Fatalf("traversal path must fail, got %v", err)
	}
	// Quota exceeded rejected.
	if _, err := artifacts.Put(t.Context(), "u-1", "ws-1", "artifacts", "big.bin", "", bytes.Repeat([]byte("b"), 500)); !errors.Is(err, conversationpg.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}

	// Sensitive personal credential paths excluded from rollbackable workspace snapshots.
	if !conversationpg.IsExcludedFromWorkspaceSnapshot("/home/fusion/.fusion/skybot-subscriptions/agy.json") ||
		!conversationpg.IsExcludedFromWorkspaceSnapshot("/home/fusion/.ssh/id_ed25519") ||
		conversationpg.IsExcludedFromWorkspaceSnapshot("/workspace/repo/main.go") {
		t.Fatal("unexpected workspace snapshot exclusion classification")
	}

	keys, _ := secretstorage.NewLocalAESKeyProvider("local-v1", map[string][]byte{"local-v1": bytes.Repeat([]byte{0x91}, 32)})
	secStore, _ := secretstorage.NewEnvelopeStore(secretstorage.NewMemoryRepository(), keys)
	creds, err := conversationpg.NewPersonalCredsService(secStore)
	if err != nil {
		t.Fatalf("NewPersonalCredsService: %v", err)
	}
	ref1, err := creds.Save(t.Context(), "org-1", "u-1", conversationpg.PersonalCredSubscription, "agy", []byte("tok-v1"))
	if err != nil {
		t.Fatalf("Save v1: %v", err)
	}
	ref2, err := creds.Save(t.Context(), "org-1", "u-1", conversationpg.PersonalCredSubscription, "agy", []byte("tok-v2"))
	if err != nil || ref1 == ref2 {
		t.Fatalf("Save v2 = (%q, %v)", ref2, err)
	}
	got, err := creds.Load(t.Context(), "org-1", "u-1", conversationpg.PersonalCredSubscription, "agy")
	if err != nil || string(got) != "tok-v2" {
		t.Fatalf("Load = (%q, %v)", got, err)
	}
	// Old SecretRef must be deleted on rotation (zero rollback version history).
	scope := secretstorage.Scope{OrgID: "org-1", OwnerID: "u-1", Purpose: "personal:skybot-subscription"}
	if _, err := secStore.Get(t.Context(), scope, ref1); !errors.Is(err, secretstorage.ErrNotFound) {
		t.Fatalf("old personal credential ref must be deleted, got %v", err)
	}
}

func TestMigratorEnforcesT3InvariantsAndIdempotentCutover(t *testing.T) {
	t.Parallel()

	store := conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink())
	mig, err := conversationpg.NewMigrator(store)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}

	validBundle := conversationpg.ExportBundle{
		UserID:             "u-1",
		WorkspaceID:        "ws-1",
		Generation:         3,
		SourceSQLiteSHA256: strings.Repeat("a", 64),
		JournalReplayed:    true,
		RecoverCompleted:   true,
		Conversations:      []conversationpg.Conversation{{ID: "c-1", Document: json.RawMessage(`{"title":"migrated"}`)}},
		Messages:           []conversationpg.Message{{ID: "m-1", ConversationID: "c-1", Ordinal: 1, Document: json.RawMessage(`{"body":"hi"}`)}},
		Turns:              []conversationpg.Turn{{ID: "t-1", ConversationID: "c-1", Status: "completed"}},
		Events:             []conversationpg.Event{{ID: "e-1", ConversationID: "c-1", TurnID: "t-1", Seq: 1, Kind: "turn.completed"}},
		Projects:           []conversationpg.Project{{ID: "p-1", Document: json.RawMessage(`{"name":"demo"}`)}},
		ProjectThreads:     []conversationpg.ProjectThread{{ID: "th-1", ProjectID: "p-1", WorktreeBranch: "feat/demo", Document: json.RawMessage(`{}`)}},
		GroupProjections:   []conversationpg.GroupProjection{{ConsumerID: "bot-1", GroupID: "g-1", TopicID: "top-1", Generation: "1", Revision: 2, AppliedSeq: 5}},
		ArchivedMetadata:   []conversationpg.ArchivedMetadata{{Kind: "turn", Identity: "t-old", Payload: json.RawMessage(`{"status":"pruned"}`)}},
	}

	// Mutant 1: pending un-replayed journal must be blocked.
	unreplayed := validBundle
	unreplayed.PendingJournalEntries = 2
	if _, err := mig.RunCutover(t.Context(), unreplayed, false); !errors.Is(err, conversationpg.ErrJournalNotReplayed) {
		t.Fatalf("expected ErrJournalNotReplayed, got %v", err)
	}

	// Mutant 2: unrecovered active turn must be blocked.
	activeTurn := validBundle
	activeTurn.Turns = []conversationpg.Turn{{ID: "t-live", ConversationID: "c-1", Status: "running"}}
	if _, err := mig.RunCutover(t.Context(), activeTurn, false); !errors.Is(err, conversationpg.ErrActiveTurnsUnrecovered) {
		t.Fatalf("expected ErrActiveTurnsUnrecovered, got %v", err)
	}

	// Mutant 3: orphan FK reference must be blocked.
	orphan := validBundle
	orphan.Messages = []conversationpg.Message{{ID: "m-bad", ConversationID: "missing-conv", Ordinal: 1}}
	if _, err := mig.RunCutover(t.Context(), orphan, false); !errors.Is(err, conversationpg.ErrIntegrityMismatch) {
		t.Fatalf("expected ErrIntegrityMismatch for orphan FK, got %v", err)
	}

	// Clean cutover transitions state to CutoverLive and is idempotent on retry.
	report, err := mig.RunCutover(t.Context(), validBundle, false)
	if err != nil || report.State != conversationpg.CutoverLive || report.ProjectThreads != 1 {
		t.Fatalf("RunCutover = (%+v, %v)", report, err)
	}
	rec, found, err := store.GetCutover(t.Context(), "u-1", "ws-1")
	if err != nil || !found || rec.State != conversationpg.CutoverLive {
		t.Fatalf("GetCutover = (%+v, %v, %v)", rec, found, err)
	}
	if report2, err := mig.RunCutover(t.Context(), validBundle, false); err != nil || report2.State != conversationpg.CutoverLive {
		t.Fatalf("idempotent retry RunCutover = (%+v, %v)", report2, err)
	}
}

func TestMemoryStoreListConversationStatuses(t *testing.T) {
	t.Parallel()
	store := conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink())
	ctx := t.Context()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	for _, id := range []string{"c-run", "c-queue", "c-wait", "c-perm", "c-prop", "c-fail", "c-deleted"} {
		if err := store.UpsertConversation(ctx, conversationpg.Conversation{
			UserID: "u-1", WorkspaceID: "ws-1", ID: id,
			Document: json.RawMessage(`{"title":"` + id + `"}`), Deleted: id == "c-deleted", UpdatedAt: now,
		}); err != nil {
			t.Fatalf("UpsertConversation %s: %v", id, err)
		}
	}
	for _, turn := range []conversationpg.Turn{
		{UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-run", ID: "t-1", Status: "succeeded", UpdatedAt: now},
		{UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-run", ID: "t-2", Status: "running", UpdatedAt: now.Add(time.Minute)},
		{UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-queue", ID: "t-3", Status: "queued", UpdatedAt: now},
		{UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-wait", ID: "t-4", Status: "waiting_question", UpdatedAt: now},
		{UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-perm", ID: "t-5", Status: "waiting_permission", UpdatedAt: now},
		{UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-fail", ID: "t-6", Status: "failed", UpdatedAt: now},
		{UserID: "u-1", WorkspaceID: "ws-1", ConversationID: "c-deleted", ID: "t-7", Status: "running", UpdatedAt: now},
	} {
		if err := store.UpsertTurn(ctx, turn); err != nil {
			t.Fatalf("UpsertTurn %s: %v", turn.ID, err)
		}
	}
	if err := store.UpsertAuxiliary(ctx, conversationpg.AuxiliaryRecord{
		UserID: "u-1", WorkspaceID: "ws-1", TableKind: "proposal", RecordID: "p-1", ParentID: "c-prop",
		Document: json.RawMessage(`{"status":"pending"}`), UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAuxiliary: %v", err)
	}

	got, err := store.ListConversationStatuses(ctx, "u-1", "ws-1")
	if err != nil {
		t.Fatalf("ListConversationStatuses: %v", err)
	}
	if _, deletedPresent := got["c-deleted"]; deletedPresent {
		t.Fatalf("deleted conversation leaked into statuses: %+v", got["c-deleted"])
	}
	if s := got["c-run"]; s.ActiveTurnCount != 1 || s.RunningTurnCount != 1 || s.LastTurnStatus != "running" {
		t.Fatalf("c-run = %+v", s)
	}
	if s := got["c-queue"]; s.ActiveTurnCount != 1 || s.QueuedTurnCount != 1 || s.LastTurnStatus != "queued" {
		t.Fatalf("c-queue = %+v", s)
	}
	if s := got["c-wait"]; s.ActiveTurnCount != 1 || s.WaitingInputCount != 1 {
		t.Fatalf("c-wait = %+v", s)
	}
	if s := got["c-perm"]; s.ActiveTurnCount != 1 || s.WaitingApprovalCount != 1 {
		t.Fatalf("c-perm = %+v", s)
	}
	if s := got["c-prop"]; s.PendingProposalCount != 1 {
		t.Fatalf("c-prop = %+v", s)
	}
	if s := got["c-fail"]; s.ActiveTurnCount != 0 || s.LastTurnStatus != "failed" {
		t.Fatalf("c-fail = %+v", s)
	}
}
