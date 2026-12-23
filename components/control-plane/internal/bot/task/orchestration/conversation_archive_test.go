package remotetask

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	runtimesnapshottest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/runtimesnapshottest"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func TestConversationArchivePreservesOrderAttemptsAndFullMessages(t *testing.T) {
	manifest := RuntimeArchiveManifest{Version: 1, TaskID: "task", WorkspaceID: "ws", ExecutionGeneration: 2, CreatedAt: time.Now().UTC()}
	full := []byte("完整的长回复")
	events := []TaskEvent{
		{Seq: 1, TaskID: "task", Type: "task.started", Snapshot: &TaskSnapshot{ExecutionGeneration: 1}},
		{Seq: 2, TaskID: "task", Type: "session.user_message", Message: "发布", WorkNodeID: "release", Attempt: 1},
		{Seq: 3, TaskID: "task", Type: "task.started", Snapshot: &TaskSnapshot{ExecutionGeneration: 2}},
		{Seq: 4, TaskID: "task", Type: "session.assistant_message", Message: "完整…", WorkNodeID: "release", Attempt: 2, Content: &taskcontract.EventContentRef{SHA256: runtimesnapshot.SHA256(full)}},
		{Seq: 5, TaskID: "task", Type: "session.tool.completed", Message: "不应成为对话正文"},
	}
	dir := t.TempDir()
	writeTestConversationTar(t, dir, manifest, events, map[string][]byte{"payload/session-content/body": full})
	if err := writeConversationArchive(dir, manifest); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, conversationArchiveFilename))
	if err != nil {
		t.Fatal(err)
	}
	var got taskcontract.ConversationArchive
	if err = json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Complete || len(got.Messages) != 2 || got.Messages[1].Text != string(full) || got.Messages[0].ExecutionGeneration != 1 || got.Messages[1].ExecutionGeneration != 2 || got.Messages[1].Attempt != 2 || got.Messages[0].ID == got.Messages[1].ID {
		t.Fatalf("archive=%+v", got)
	}
	store := runtimesnapshottest.NewMemoryStore()
	catalog := runtimesnapshottest.NewMemoryCatalog()
	service := runtimesnapshot.NewService(store, catalog, runtimesnapshot.Limits{})
	_, err = service.Capture(t.Context(), runtimesnapshot.CaptureRequest{SnapshotID: "snap", TaskID: "task", RuntimeGeneration: 1, ExecutionGeneration: 2, RootDir: dir, Paths: []string{conversationArchiveFilename}})
	if err != nil {
		t.Fatal(err)
	}
	coordinator, _ := NewServiceRuntimeSnapshotCoordinator(service, t.TempDir())
	// 来源目录消失后仍按持久对象读取，且必须匹配 workspace/task。
	if err = os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	view, err := coordinator.ReadConversationArchive(t.Context(), "ws", "task", "snap")
	if err != nil || view.Document == nil || view.Document.Messages[1].Text != string(full) {
		t.Fatalf("view=%+v err=%v", view, err)
	}
	if _, err = coordinator.ReadConversationArchive(t.Context(), "other", "task", "snap"); err == nil {
		t.Fatal("cross-workspace read succeeded")
	}
}

func TestConversationArchiveRebuildsLegacyStructuredMessages(t *testing.T) {
	manifest := RuntimeArchiveManifest{Version: 1, TaskID: "task", WorkspaceID: "ws", RuntimeGeneration: 1, ExecutionGeneration: 1, CreatedAt: time.Now().UTC()}
	ui := json.RawMessage(`{"uiArtifact":{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}}`)
	events := []TaskEvent{
		{Seq: 1, TaskID: "task", Type: "session.turn.started", WorkNodeID: "node", SessionID: "s", Attempt: 1},
		{Seq: 2, TaskID: "task", Type: "session.assistant_message", WorkNodeID: "node", SessionID: "s", Attempt: 1, Message: "说明"},
		{Seq: 3, TaskID: "task", Type: "session.tool.completed", WorkNodeID: "node", SessionID: "s", Attempt: 1, ToolCallID: "call", Data: ui},
		{Seq: 4, TaskID: "task", Type: "session.assistant_message", WorkNodeID: "node", SessionID: "s", Attempt: 1, Message: "结论"},
		{Seq: 5, TaskID: "task", Type: "session.tool.completed", WorkNodeID: "node", SessionID: "s", Attempt: 2, ToolCallID: "call", Data: ui},
	}
	dir := t.TempDir()
	writeTestConversationTar(t, dir, manifest, events, nil)
	if err := writeConversationArchive(dir, manifest); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, conversationArchiveFilename))
	if err != nil {
		t.Fatal(err)
	}
	var created taskcontract.ConversationArchive
	if err = json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Messages) != 2 || len(created.Messages[0].Content) != 3 || created.Messages[0].Content[1].Type != "ui" || created.Messages[0].Text != "说明结论" || len(created.Messages[1].Content) != 1 {
		t.Fatalf("archive lost message order/attempt: %#v", created.Messages)
	}
	legacy := taskcontract.ConversationArchive{Version: 1, TaskID: "task", WorkspaceID: "ws", ExecutionGeneration: 1, Complete: true, ExportedAt: manifest.CreatedAt, Messages: []taskcontract.ArchivedMessage{{Role: "assistant", Text: "说明结论"}}}
	old, _ := json.Marshal(legacy)
	if err = os.WriteFile(filepath.Join(dir, conversationArchiveFilename), old, 0o600); err != nil {
		t.Fatal(err)
	}
	service := runtimesnapshot.NewService(runtimesnapshottest.NewMemoryStore(), runtimesnapshottest.NewMemoryCatalog(), runtimesnapshot.Limits{})
	if _, err = service.Capture(t.Context(), runtimesnapshot.CaptureRequest{SnapshotID: "legacy", TaskID: "task", RuntimeGeneration: 1, ExecutionGeneration: 1, RootDir: dir, Paths: []string{runtimeArchiveFilename, conversationArchiveFilename}}); err != nil {
		t.Fatal(err)
	}
	coordinator, _ := NewServiceRuntimeSnapshotCoordinator(service, t.TempDir())
	view, err := coordinator.ReadConversationArchive(t.Context(), "ws", "task", "legacy")
	if err != nil || view.Document == nil || len(view.Document.Messages) != 2 || len(view.Document.Messages[0].Content) != 3 || view.Document.Messages[0].Content[1].Type != "ui" {
		t.Fatalf("legacy projection lost UI: %#v, %v", view, err)
	}
}

func TestConversationArchiveReadsExternalFormalSnapshot(t *testing.T) {
	manifest := RuntimeArchiveManifest{Version: 1, TaskID: "task", WorkspaceID: "ws", RuntimeGeneration: 1, ExecutionGeneration: 1}
	text := strings.Repeat("a", 5<<20)
	full := contentv1.Snapshot{ID: "reply", Role: "assistant", ContentRevision: 3, Text: text, Content: chatcontent.FromResult(text, nil)}
	body, _ := json.Marshal(full)
	digest := runtimesnapshot.SHA256(body)
	stub := map[string]any{"id": full.ID, "role": full.Role, "contentRevision": full.ContentRevision, "contentRef": contentv1.Reference{ID: digest, SHA256: digest, Size: int64(len(body))}}
	data, _ := json.Marshal(map[string]any{"message": stub})
	events := []TaskEvent{{Seq: 1, TaskID: "task", Type: "session.assistant_message", WorkNodeID: "node", Attempt: 1, Data: data}}
	dir := t.TempDir()
	writeTestConversationTar(t, dir, manifest, events, map[string][]byte{"payload/session-content/body": body})
	if err := writeConversationArchive(dir, manifest); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(filepath.Join(dir, conversationArchiveFilename))
	if err != nil {
		t.Fatal(err)
	}
	var got taskcontract.ConversationArchive
	if err = json.Unmarshal(encoded, &got); err != nil || len(got.Messages) != 1 || got.Messages[0].ID != "reply" || got.Messages[0].Text != text || got.Messages[0].ContentRevision != 3 {
		t.Fatalf("external message lost: %v", err)
	}
}

func TestConversationArchiveRejectsMissingContentAndWrongIdentity(t *testing.T) {
	manifest := RuntimeArchiveManifest{Version: 1, TaskID: "task", WorkspaceID: "ws", ExecutionGeneration: 1}
	for _, test := range []struct {
		name   string
		events []TaskEvent
	}{
		{"missing body", []TaskEvent{{Seq: 1, TaskID: "task", Type: "session.assistant_message", Content: &taskcontract.EventContentRef{SHA256: runtimesnapshot.SHA256([]byte("missing"))}}}},
		{"other task", []TaskEvent{{Seq: 1, TaskID: "other", Type: "session.user_message", Message: "secret"}}},
		{"duplicate sequence", []TaskEvent{{Seq: 1, TaskID: "task", Type: "session.user_message"}, {Seq: 1, TaskID: "task", Type: "session.assistant_message"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestConversationTar(t, dir, manifest, test.events, nil)
			if err := writeConversationArchive(dir, manifest); err == nil {
				t.Fatal("invalid archive accepted")
			}
		})
	}
}

func writeTestConversationTar(t *testing.T, dir string, manifest RuntimeArchiveManifest, events []TaskEvent, files map[string][]byte) {
	t.Helper()
	metadata, err := json.Marshal(map[string]any{"manifest": manifest, "events": events, "sequence": len(events)})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	entries := map[string][]byte{"metadata.json": metadata}
	for k, v := range files {
		entries[k] = v
	}
	for name, body := range entries {
		if err = w.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, runtimeArchiveFilename), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

type changingConversationArchive struct {
	*fakeRuntimeSnapshots
	onRead func()
}

func (c *changingConversationArchive) ReadConversationArchive(context.Context, string, string, string) (taskcontract.ConversationArchiveView, error) {
	c.onRead()
	return taskcontract.ConversationArchiveView{Status: "ready", Document: &taskcontract.ConversationArchive{TaskID: "task", ExecutionGeneration: 1}}, nil
}

func TestConversationArchiveDoesNotReturnOldGenerationDuringRebuild(t *testing.T) {
	manager := &Manager{records: map[string]persistedRecord{"task": {WorkspaceID: "ws", SnapshotID: "snap", SnapshotStatus: "ready", ActiveExecutionGeneration: 1, RetentionExecutionGeneration: 1}}}
	manager.runtimeSnapshots = &changingConversationArchive{fakeRuntimeSnapshots: &fakeRuntimeSnapshots{}, onRead: func() {
		manager.mu.Lock()
		defer manager.mu.Unlock()
		record := manager.records["task"]
		record.ActiveExecutionGeneration = 2
		manager.records["task"] = record
	}}
	view, err := manager.GetConversationArchive(t.Context(), "ws", "task")
	if err != nil || view.Status != "not_started" || view.Document != nil {
		t.Fatalf("stale archive=%+v err=%v", view, err)
	}
}

func TestConversationExportFailureDoesNotBlockRuntimeSnapshot(t *testing.T) {
	manifest := RuntimeArchiveManifest{Version: 1, TaskID: "task", WorkspaceID: "ws", RuntimeGeneration: 1, ExecutionGeneration: 1, CreatedAt: time.Now().UTC()}
	dir := t.TempDir()
	writeTestConversationTar(t, dir, manifest, []TaskEvent{{Seq: 1, TaskID: "task", Type: "session.assistant_message", Content: &taskcontract.EventContentRef{SHA256: runtimesnapshot.SHA256([]byte("missing"))}}}, nil)
	body, err := os.ReadFile(filepath.Join(dir, runtimeArchiveFilename))
	if err != nil {
		t.Fatal(err)
	}
	runner := &archiveRunner{fakeRunner: &fakeRunner{}, manifest: runnerport.RuntimeArchiveManifest{Version: 1, TaskID: "task", WorkspaceID: "ws", RuntimeGeneration: 1, ExecutionGeneration: 1, CreatedAt: manifest.CreatedAt}, archive: body}
	service := runtimesnapshot.NewService(runtimesnapshottest.NewMemoryStore(), runtimesnapshottest.NewMemoryCatalog(), runtimesnapshot.Limits{})
	coordinator, _ := NewServiceRuntimeSnapshotCoordinator(service, t.TempDir())
	record, err := coordinator.Capture(t.Context(), CaptureRuntimeRequest{SnapshotID: "snap", WorkspaceID: "ws", TaskID: "task", RuntimeGeneration: 1, ExecutionGeneration: 1, Runner: runner})
	if err != nil || record.Status != runtimesnapshot.SnapshotReady {
		t.Fatalf("recovery snapshot=%+v err=%v", record, err)
	}
	view, err := coordinator.ReadConversationArchive(t.Context(), "ws", "task", "snap")
	if err != nil || view.Status != "failed" || view.Document != nil {
		t.Fatalf("view=%+v err=%v", view, err)
	}
	stored, _, _, err := service.ReadFile(t.Context(), "snap", runtimeArchiveFilename)
	if err != nil || !bytes.Equal(stored, body) {
		t.Fatal("recovery material changed", err)
	}
}

func TestTerminalConversationCaptureDoesNotExpireUnlimitedRuntime(t *testing.T) {
	now := time.Now().UTC()
	record := persistedRecord{TaskID: "unlimited", WorkspaceID: "ws", SandboxID: "sandbox", ActiveExecutionGeneration: 1, RuntimeGeneration: 1, Request: testOwnedRequest(CreateRequest{Runtime: RuntimeSelection{MaxRetentionSeconds: 0}})}
	coordinator := &fakeRuntimeSnapshotCoordinator{captureResult: runtimesnapshot.SnapshotRecord{Status: runtimesnapshot.SnapshotReady, ManifestSHA256: "digest", Manifest: runtimesnapshot.Manifest{TaskID: "unlimited", RuntimeGeneration: 1, ExecutionGeneration: 1}}}
	manager := &Manager{runtimeSnapshots: coordinator, repository: newMemoryRecordRepository(record), now: func() time.Time { return now }, ctx: t.Context(), records: map[string]persistedRecord{record.TaskID: record}}
	manager.observeTerminal(t.Context(), record.TaskID, sandbox.Handle{}, &fakeRunner{}, testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: "ws", Status: TaskCompleted, ExecutionGeneration: 1}))
	manager.wg.Wait()
	got := manager.records[record.TaskID]
	if got.RetainUntil != nil || got.SnapshotStatus != "ready" || got.SnapshotID == "" {
		t.Fatalf("unlimited runtime=%+v", got)
	}
}
