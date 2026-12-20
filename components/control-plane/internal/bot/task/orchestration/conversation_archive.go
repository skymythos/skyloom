package remotetask

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

const conversationArchiveFilename = "conversation.json"
const conversationArchiveFailureFilename = "conversation-status.json"
const maxConversationArchiveBytes = 32 << 20

type conversationArchiveReader interface {
	ReadConversationArchive(context.Context, string, string, string) (taskcontract.ConversationArchiveView, error)
}

// GetConversationArchive 只读取匹配当前 Task 执行代的持久快照，旧导出不会覆盖新执行的状态。
func (m *Manager) GetConversationArchive(ctx context.Context, workspaceID, taskID string) (taskcontract.ConversationArchiveView, error) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || workspaceID == "" || record.WorkspaceID != workspaceID {
		return taskcontract.ConversationArchiveView{}, ErrTaskNotFound
	}
	reader, ok := m.runtimeSnapshots.(conversationArchiveReader)
	if !ok || retiredLocalRecord(record) {
		if !retiredLocalRecord(record) {
			if view, handled, archErr := m.inProcessConversationArchive(ctx, workspaceID, taskID, record); handled || archErr != nil {
				return view, archErr
			}
		}
		return taskcontract.ConversationArchiveView{Status: "unavailable"}, nil
	}
	if m.isInProcessRunnerRecord(record) && (record.RetentionExecutionGeneration == 0 || record.RetentionExecutionGeneration == record.ActiveExecutionGeneration) {
		if view, handled, archErr := m.inProcessConversationArchive(ctx, workspaceID, taskID, record); handled || archErr != nil {
			return view, archErr
		}
	}
	if record.SnapshotID == "" {
		if view, handled, archErr := m.inProcessConversationArchive(ctx, workspaceID, taskID, record); handled || archErr != nil {
			return view, archErr
		}
		return taskcontract.ConversationArchiveView{Status: "not_started"}, nil
	}
	if record.RetentionExecutionGeneration != record.ActiveExecutionGeneration {
		return taskcontract.ConversationArchiveView{Status: "not_started"}, nil
	}
	if record.SnapshotStatus != string(runtimesnapshot.SnapshotReady) {
		status := "pending"
		if record.SnapshotStatus == string(runtimesnapshot.SnapshotFailed) {
			status = "failed"
		}
		return taskcontract.ConversationArchiveView{Status: status}, nil
	}
	view, err := reader.ReadConversationArchive(ctx, workspaceID, taskID, record.SnapshotID)
	if err != nil {
		return taskcontract.ConversationArchiveView{}, err
	}
	if view.Status == "unavailable" || view.Status == "failed" {
		if alt, handled, altErr := m.inProcessConversationArchive(ctx, workspaceID, taskID, record); handled || altErr != nil {
			return alt, altErr
		}
	}
	m.mu.RLock()
	current, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || current.WorkspaceID != workspaceID {
		return taskcontract.ConversationArchiveView{}, ErrTaskNotFound
	}
	if current.SnapshotID != record.SnapshotID || current.ActiveExecutionGeneration != record.ActiveExecutionGeneration || current.RetentionExecutionGeneration != record.RetentionExecutionGeneration {
		return taskcontract.ConversationArchiveView{Status: "not_started"}, nil
	}
	return view, nil
}

func (c *ServiceRuntimeSnapshotCoordinator) ReadConversationArchive(ctx context.Context, workspaceID, taskID, snapshotID string) (taskcontract.ConversationArchiveView, error) {
	body, entry, manifest, err := c.service.ReadFile(ctx, snapshotID, conversationArchiveFilename)
	if errors.Is(err, runtimesnapshot.ErrNotFound) {
		_, _, failureManifest, failureErr := c.service.ReadFile(ctx, snapshotID, conversationArchiveFailureFilename)
		if failureErr == nil && failureManifest.TaskID == taskID {
			return taskcontract.ConversationArchiveView{Status: "failed"}, nil
		}
		if failureErr != nil && !errors.Is(failureErr, runtimesnapshot.ErrNotFound) {
			return taskcontract.ConversationArchiveView{}, failureErr
		}
		return taskcontract.ConversationArchiveView{Status: "unavailable"}, nil
	}
	if err != nil {
		return taskcontract.ConversationArchiveView{}, err
	}
	var document taskcontract.ConversationArchive
	if len(body) > maxConversationArchiveBytes || json.Unmarshal(body, &document) != nil || document.Version != 1 || document.TaskID != taskID || document.WorkspaceID != workspaceID || manifest.TaskID != taskID || manifest.ExecutionGeneration != document.ExecutionGeneration {
		return taskcontract.ConversationArchiveView{}, ErrRuntimeArchiveInvalid
	}
	if document.ContentVersion == 0 {
		document, err = c.legacyConversationArchive(ctx, snapshotID, document, manifest)
		if err != nil {
			return taskcontract.ConversationArchiveView{}, err
		}
	}
	return taskcontract.ConversationArchiveView{Status: "ready", SnapshotID: snapshotID, SHA256: entry.SHA256, Document: &document}, nil
}

func (c *ServiceRuntimeSnapshotCoordinator) legacyConversationArchive(ctx context.Context, snapshotID string, document taskcontract.ConversationArchive, manifest runtimesnapshot.Manifest) (taskcontract.ConversationArchive, error) {
	runtime, _, _, err := c.service.ReadFile(ctx, snapshotID, runtimeArchiveFilename)
	if errors.Is(err, runtimesnapshot.ErrNotFound) {
		for i := range document.Messages {
			document.Messages[i].Content = chatcontent.FromResult(document.Messages[i].Text, nil)
			document.Messages[i].ContentRevision = 1
		}
		document.ContentVersion = 1
		return document, nil
	}
	if err != nil {
		return document, err
	}
	dir, err := os.MkdirTemp("", "fusion-archive-projection-")
	if err != nil {
		return document, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err = os.WriteFile(filepath.Join(dir, runtimeArchiveFilename), runtime, 0o600); err != nil {
		return document, err
	}
	expected := RuntimeArchiveManifest{TaskID: document.TaskID, WorkspaceID: document.WorkspaceID, RuntimeGeneration: manifest.RuntimeGeneration, ExecutionGeneration: manifest.ExecutionGeneration, CreatedAt: document.ExportedAt}
	if err = writeConversationArchive(dir, expected); err != nil {
		return document, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return document, err
	}
	defer func() { _ = root.Close() }()
	body, err := root.ReadFile(conversationArchiveFilename)
	if err != nil {
		return document, err
	}
	var projected taskcontract.ConversationArchive
	if json.Unmarshal(body, &projected) != nil {
		return document, ErrRuntimeArchiveInvalid
	}
	return projected, nil
}

// writeConversationArchive 从已落盘的恢复包生成独立 JSON。只保留会话消息，不把配置、凭据或工具事件当作聊天正文。
func writeConversationArchive(directory string, expected RuntimeArchiveManifest) error {
	archive, err := os.Open(filepath.Join(directory, runtimeArchiveFilename))
	if err != nil {
		return err
	}
	defer archive.Close()
	reader := tar.NewReader(archive)
	var metadata struct {
		Manifest RuntimeArchiveManifest `json:"manifest"`
		Events   []TaskEvent            `json:"events"`
		Sequence uint64                 `json:"sequence"`
	}
	found := false
	for {
		header, readErr := reader.Next()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
		if header.Name != "metadata.json" {
			continue
		}
		if header.Size > maxConversationArchiveBytes || header.Typeflag != tar.TypeReg {
			return ErrRuntimeArchiveInvalid
		}
		if err = json.NewDecoder(io.LimitReader(reader, maxConversationArchiveBytes+1)).Decode(&metadata); err != nil {
			return err
		}
		found = true
		break
	}
	if !found || metadata.Manifest.TaskID != expected.TaskID || metadata.Manifest.WorkspaceID != expected.WorkspaceID || metadata.Manifest.ExecutionGeneration != expected.ExecutionGeneration || metadata.Manifest.RuntimeGeneration != expected.RuntimeGeneration {
		return ErrRuntimeArchiveInvalid
	}
	document := taskcontract.ConversationArchive{Version: 1, TaskID: expected.TaskID, WorkspaceID: expected.WorkspaceID, ExecutionGeneration: expected.ExecutionGeneration, ExportedAt: expected.CreatedAt, ThroughSequence: metadata.Sequence, Complete: true, Messages: []taskcontract.ArchivedMessage{}}
	refs := map[string][]int{}
	snapshotRefs := map[string][]int{}
	generation := 1
	var lastSequence uint64
	for eventIndex, event := range metadata.Events {
		if event.TaskID != expected.TaskID || event.Seq <= lastSequence || event.Seq > metadata.Sequence {
			return ErrRuntimeArchiveInvalid
		}
		lastSequence = event.Seq
		var data struct {
			Message *contentv1.Snapshot `json:"message"`
		}
		if json.Unmarshal(event.Data, &data) == nil && data.Message != nil && data.Message.ContentRef != nil {
			ref := data.Message.ContentRef
			if ref.ID == "" || ref.ID != ref.SHA256 || ref.Size <= 0 || ref.Size > maxConversationArchiveBytes {
				return ErrRuntimeArchiveInvalid
			}
			snapshotRefs[ref.SHA256] = append(snapshotRefs[ref.SHA256], eventIndex)
		}
		if event.Snapshot != nil && event.Snapshot.ExecutionGeneration > 0 {
			generation = event.Snapshot.ExecutionGeneration
		}
		role := ""
		switch event.Type {
		case "session.user_message":
			role = "user"
		case "session.assistant_message":
			role = "assistant"
		default:
			continue
		}
		index := len(document.Messages)
		document.Messages = append(document.Messages, taskcontract.ArchivedMessage{ID: fmt.Sprintf("%s:%d", expected.TaskID, event.Seq), Sequence: event.Seq, Role: role, WorkNodeID: event.WorkNodeID, SessionID: event.SessionID, Attempt: event.Attempt, ExecutionGeneration: generation, Text: event.Message, At: event.At})
		if event.Content != nil {
			refs[event.Content.SHA256] = append(refs[event.Content.SHA256], index)
		}
	}
	if len(refs) > 0 || len(snapshotRefs) > 0 {
		if _, err = archive.Seek(0, io.SeekStart); err != nil {
			return err
		}
		reader = tar.NewReader(archive)
		for {
			header, readErr := reader.Next()
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				return readErr
			}
			if !strings.HasPrefix(header.Name, "payload/session-content/") || header.Typeflag != tar.TypeReg || header.Size > maxConversationArchiveBytes {
				continue
			}
			body, readErr := io.ReadAll(io.LimitReader(reader, maxConversationArchiveBytes+1))
			if readErr != nil {
				return readErr
			}
			digest := runtimesnapshot.SHA256(body)
			for _, index := range refs[digest] {
				document.Messages[index].Text = string(body)
			}
			delete(refs, digest)
			for _, index := range snapshotRefs[digest] {
				restored, restoreErr := restoreArchiveSnapshot(metadata.Events[index].Data, body)
				if restoreErr != nil {
					return restoreErr
				}
				metadata.Events[index].Data = restored
			}
			delete(snapshotRefs, digest)
		}
		if len(refs) > 0 || len(snapshotRefs) > 0 {
			return fmt.Errorf("%w: conversation message body missing", ErrRuntimeArchiveInvalid)
		}
	}
	// 将外置正文还原给事件后再按正式消息快照归并，工具细节本身不进入归档。
	bodies := make(map[uint64]string, len(document.Messages))
	for _, message := range document.Messages {
		bodies[message.Sequence] = message.Text
	}
	for i := range metadata.Events {
		if body, ok := bodies[metadata.Events[i].Seq]; ok {
			metadata.Events[i].Message = body
		}
	}
	document.Messages = archiveFormalMessages(expected.TaskID, metadata.Events)
	document.ContentVersion = 1
	body, err := json.Marshal(document)
	if err != nil {
		return err
	}
	if len(body) > maxConversationArchiveBytes {
		return ErrRuntimeArchiveInvalid
	}
	return os.WriteFile(filepath.Join(directory, conversationArchiveFilename), body, 0o600)
}
