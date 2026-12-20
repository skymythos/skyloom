package managed

import (
	"encoding/json"
	"errors"

	taskruntime "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/runtime"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

// managedFinalSnapshot 只读取当前 WorkNode 及 attempt 的最后一条正式消息快照。
func managedFinalSnapshot(events []taskruntime.ManagedEvent) *contentv1.Snapshot {
	var message *contentv1.Snapshot
	tracker := managedSnapshotTracker{seen: make(map[string]bool)}
	for _, event := range events {
		candidate := managedEventSnapshot(event)
		if candidate != nil && tracker.accept(candidate) {
			message = candidate
		}
	}
	return message
}

func managedEventSnapshot(event taskruntime.ManagedEvent) *contentv1.Snapshot {
	if event.WorkNodeID != managedWorkNodeID || event.Attempt != 1 {
		return nil
	}
	var data struct {
		Message *contentv1.Snapshot `json:"message"`
	}
	if json.Unmarshal(event.Data, &data) != nil || data.Message == nil || data.Message.Role != "assistant" || data.Message.ID == "" {
		return nil
	}
	return data.Message
}

type managedSnapshotTracker struct {
	currentID string
	revision  uint64
	seen      map[string]bool
}

func (t *managedSnapshotTracker) accept(message *contentv1.Snapshot) bool {
	if message.ID != t.currentID {
		if t.seen[message.ID] {
			return false
		}
		t.currentID, t.revision = message.ID, 0
		t.seen[message.ID] = true
	}
	if message.ContentRevision <= t.revision {
		return false
	}
	t.revision = message.ContentRevision
	return true
}

func managedSnapshotContent(message *contentv1.Snapshot) ([]contentv1.Part, error) {
	if message == nil {
		return nil, nil
	}
	if message.Content == nil {
		return nil, errors.New("managed message content unavailable")
	}
	return chatcontent.Clone(message.Content), nil
}
