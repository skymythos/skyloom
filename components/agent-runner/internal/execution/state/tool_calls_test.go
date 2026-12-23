package state

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 同名工具在不同节点、Session 和重试中必须有独立身份，部分更新不能清空旧参数。
func TestToolCallsMergeAndKeepAttemptIdentity(t *testing.T) {
	s, fence := journalFixture(t)
	a, err := s.BeginAttempt(t.Context(), fence, "a", "model", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.BeginAttempt(t.Context(), fence, "b", "model", nil)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	patch := automation.ToolCall{SessionID: "s", ToolCallID: "same", Name: "bash", Kind: "execute", Status: "in_progress", StartedAt: &at, UpdatedAt: at, Input: &automation.ToolContent{Text: "false"}}
	for _, identity := range []string{"a", "b"} {
		attempt := a
		if identity == "b" {
			attempt = b
		}
		if err = s.RecordToolCall(t.Context(), fence, attempt, patch); err != nil {
			t.Fatal(err)
		}
	}
	patch.Input = nil
	patch.Output = &automation.ToolContent{Text: "0"}
	patch.Status = "completed"
	patch.FinishedAt = &at
	if err = s.RecordToolCall(t.Context(), fence, a, patch); err != nil {
		t.Fatal(err)
	}
	patch.Status = "pending"
	patch.Output = nil
	patch.StartedAt = nil
	patch.FinishedAt = nil
	if err = s.RecordToolCall(t.Context(), fence, a, patch); err != nil {
		t.Fatal(err)
	}
	page, err := s.ToolCalls(t.Context(), "run", 1, 0)
	if err != nil || len(page.Calls) != 2 || page.Calls[0].ID == page.Calls[1].ID {
		t.Fatal(page, err)
	}
	done := page.Calls[1]
	if done.Status != "completed" || done.Input.Text != "false" || done.Output.Text != "0" || done.StartedAt == nil || done.FinishedAt == nil {
		t.Fatal(done)
	}
	if _, err = s.FinishAttempt(t.Context(), fence, a.ID, "failed", nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordToolCall(t.Context(), fence, a, patch); !errors.Is(err, ErrRunConflict) {
		t.Fatal(err)
	}
	retry, err := s.BeginAttempt(t.Context(), fence, "a", "model", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordToolCall(t.Context(), fence, retry, patch); err != nil {
		t.Fatal(err)
	}
	after, err := s.ToolCalls(t.Context(), "run", 1, page.Next)
	if err != nil || len(after.Calls) != 1 || after.Calls[0].ID == done.ID || after.Calls[0].Attempt != 2 || after.Calls[0].StartedAt != nil {
		t.Fatal(after, err)
	}
	newer, err := s.AcquireWriter(t.Context(), "run", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordToolCall(t.Context(), fence, retry, patch); !errors.Is(err, ErrStaleWriter) {
		t.Fatal(err)
	}
	empty, err := s.ToolCalls(t.Context(), "run", newer.RuntimeGeneration, 0)
	if err != nil || len(empty.Calls) != 0 {
		t.Fatal(empty, err)
	}
}

// 并行通知在 SQLite 同一事务中分配修订号；重复读页和数据库重新打开不会丢记录。
func TestToolCallsConcurrentPagingAndReopen(t *testing.T) {
	s, fence := journalFixture(t)
	attempt, err := s.BeginAttempt(t.Context(), fence, "a", "model", nil)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range automation.ToolSyncLimit + 3 {
		wg.Go(func() {
			err := s.RecordToolCall(t.Context(), fence, attempt, automation.ToolCall{SessionID: "s", ToolCallID: fmt.Sprint(i), UpdatedAt: time.Now().UTC()})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	page, err := s.ToolCalls(t.Context(), "run", 1, 0)
	if err != nil || len(page.Calls) != automation.ToolSyncLimit || !page.HasMore {
		t.Fatal(page, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.path[:len(s.path)-len(databaseFilename)-1])
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	}()
	rest, err := reopened.ToolCalls(t.Context(), "run", 1, page.Next)
	if err != nil || rest.HasMore || len(rest.Calls) != 3 || rest.Next <= page.Next {
		t.Fatal(rest, err)
	}
}
