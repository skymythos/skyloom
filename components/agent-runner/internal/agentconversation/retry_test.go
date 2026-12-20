package agentconversation

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func retryFixture(source api.Acceptance, id string) api.Accept {
	q := fixture(id)
	q.CreateConversation = false
	q.Conversation = source.Conversation
	q.Message.ConversationID = source.Conversation.ID
	q.Message.Text = source.Message.Text
	q.Message.SkillReferences = source.Message.SkillReferences
	q.Turn.ConversationID = source.Conversation.ID
	q.Turn.RetrySourceTurnID = source.Turn.ID
	return q
}

func failedSource(t *testing.T, s *Store, id string, accept api.Accept) api.Acceptance {
	t.Helper()
	accepted, fresh, err := s.Accept(t.Context(), accept, "source-"+id)
	if err != nil || !fresh {
		t.Fatalf("accept source: fresh=%v err=%v", fresh, err)
	}
	if err = s.FailInterrupted(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	return accepted
}

func userMessages(t *testing.T, s *Store, conversation string) int {
	t.Helper()
	detail, err := s.Detail(t.Context(), "workspace", conversation)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, message := range detail.Messages {
		if message.Role == "user" {
			count++
		}
	}
	return count
}

func TestRetryFailedTurnReusesMessageIdempotentlyAndAfterRestart(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	seed := fixture("retry-source")
	seed.Message.SkillReferences = json.RawMessage(`[{"capabilityId":"review","releaseVersion":"1.0.0"}]`)
	source := failedSource(t, s, "retry-source", seed)
	retry, fresh, err := s.Accept(t.Context(), retryFixture(source, "retry"), "retry")
	if err != nil || !fresh || retry.Message.ID != source.Message.ID || retry.Turn.MessageID != source.Message.ID {
		t.Fatalf("retry=%+v fresh=%v err=%v", retry, fresh, err)
	}
	replay, fresh, err := s.Accept(t.Context(), retryFixture(source, "retry"), "retry")
	if err != nil || fresh || replay.Turn.ID != retry.Turn.ID || replay.Message.ID != source.Message.ID {
		t.Fatalf("replay=%+v fresh=%v err=%v", replay, fresh, err)
	}
	if got := userMessages(t, s, source.Conversation.ID); got != 1 {
		t.Fatalf("user messages=%d, want 1", got)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	persisted, err := s.Find(t.Context(), "workspace", "retry")
	if err != nil || persisted.Turn.ID != retry.Turn.ID || persisted.Message.ID != source.Message.ID || userMessages(t, s, source.Conversation.ID) != 1 {
		t.Fatalf("persisted=%+v err=%v", persisted, err)
	}
}

func TestRetryCanRetryItsOwnFailure(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	source := failedSource(t, s, "source", fixture("source"))
	first, fresh, err := s.Accept(t.Context(), retryFixture(source, "first-retry"), "first-retry")
	if err != nil || !fresh {
		t.Fatalf("first retry fresh=%v err=%v", fresh, err)
	}
	if err = s.FailInterrupted(t.Context(), "workspace", first.Conversation.ID, first.Turn.ID); err != nil {
		t.Fatal(err)
	}
	second, fresh, err := s.Accept(t.Context(), retryFixture(first, "second-retry"), "second-retry")
	if err != nil || !fresh || second.Message.ID != source.Message.ID || second.Turn.MessageID != source.Message.ID || userMessages(t, s, source.Conversation.ID) != 1 {
		t.Fatalf("second=%+v fresh=%v err=%v", second, fresh, err)
	}
}

func TestRetryDifferentKeysSerializeOnOneSource(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	source := failedSource(t, s, "concurrent-source", fixture("concurrent-source"))
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, _, err := s.Accept(t.Context(), retryFixture(source, "retry-"+id), "retry-"+id)
			results <- err
		}(id)
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatalf("retry error=%v", err)
		}
	}
	if successes != 1 || userMessages(t, s, source.Conversation.ID) != 1 {
		t.Fatalf("successes=%d", successes)
	}
}

func TestRetryRejectsInvalidSourceOrChangedInput(t *testing.T) {
	t.Parallel()
	t.Run("source is not failed", func(t *testing.T) {
		s := openTest(t)
		source, fresh, err := s.Accept(t.Context(), fixture("queued"), "queued")
		if err != nil || !fresh {
			t.Fatal(err)
		}
		if _, _, err = s.Accept(t.Context(), retryFixture(source, "retry"), "retry"); !errors.Is(err, ErrConflict) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("source belongs to another conversation", func(t *testing.T) {
		s := openTest(t)
		source := failedSource(t, s, "first", fixture("first"))
		other := failedSource(t, s, "second", fixture("second"))
		candidate := retryFixture(source, "cross")
		candidate.Conversation = other.Conversation
		candidate.Message.ConversationID, candidate.Turn.ConversationID = other.Conversation.ID, other.Conversation.ID
		if _, _, err := s.Accept(t.Context(), candidate, "cross"); !errors.Is(err, ErrConflict) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("source is no longer latest", func(t *testing.T) {
		s := openTest(t)
		source := failedSource(t, s, "old", fixture("old"))
		next := fixture("next")
		next.CreateConversation = false
		next.Conversation = source.Conversation
		next.Message.ConversationID, next.Turn.ConversationID = source.Conversation.ID, source.Conversation.ID
		failedSource(t, s, "next", next)
		if _, _, err := s.Accept(t.Context(), retryFixture(source, "old-retry"), "old-retry"); !errors.Is(err, ErrConflict) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("text or skills changed", func(t *testing.T) {
		s := openTest(t)
		seed := fixture("skills")
		seed.Message.SkillReferences = json.RawMessage(`[{"capabilityId":"one"}]`)
		source := failedSource(t, s, "skills", seed)
		changedText := retryFixture(source, "changed-text")
		changedText.Message.Text = "changed"
		if _, _, err := s.Accept(t.Context(), changedText, "changed-text"); !errors.Is(err, ErrConflict) {
			t.Fatalf("text err=%v", err)
		}
		changedSkills := retryFixture(source, "changed-skills")
		changedSkills.Message.SkillReferences = json.RawMessage(`[{"capabilityId":"two"}]`)
		if _, _, err := s.Accept(t.Context(), changedSkills, "changed-skills"); !errors.Is(err, ErrConflict) {
			t.Fatalf("skills err=%v", err)
		}
	})
	t.Run("source predates clean context", func(t *testing.T) {
		s := openTest(t)
		source := failedSource(t, s, "clean", fixture("clean"))
		if err := s.CleanContext(t.Context(), "workspace", source.Conversation.ID, "clean"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Accept(t.Context(), retryFixture(source, "clean-retry"), "clean-retry"); !errors.Is(err, ErrConflict) {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestOrdinarySameTextStillCreatesANewUserMessage(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	source := failedSource(t, s, "ordinary-source", fixture("ordinary-source"))
	next := fixture("ordinary-next")
	next.CreateConversation = false
	next.Conversation = source.Conversation
	next.Message.ConversationID, next.Turn.ConversationID = source.Conversation.ID, source.Conversation.ID
	next.Message.Text = source.Message.Text
	accepted, fresh, err := s.Accept(t.Context(), next, "ordinary-next")
	if err != nil || !fresh || accepted.Message.ID == source.Message.ID || userMessages(t, s, source.Conversation.ID) != 2 {
		t.Fatalf("accepted=%+v fresh=%v err=%v", accepted, fresh, err)
	}
}

func TestDetailPageIncludesFailedRetriesAndSupportsRepeatedRetry(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	source := failedSource(t, s, "paged-retry", fixture("paged-retry"))
	first, fresh, err := s.Accept(t.Context(), retryFixture(source, "first-retry"), "first-retry")
	if err != nil || !fresh {
		t.Fatalf("first retry fresh=%v err=%v", fresh, err)
	}
	if err = s.FailInterrupted(t.Context(), "workspace", first.Conversation.ID, first.Turn.ID); err != nil {
		t.Fatal(err)
	}
	page, err := s.DetailPage(t.Context(), "workspace", source.Conversation.ID, api.HistoryQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || len(page.Turns) != 2 || page.Turns[0].ID != source.Turn.ID || page.Turns[1].ID != first.Turn.ID {
		t.Fatalf("page before reopen=%+v", page)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	reopened, err := s.DetailPage(t.Context(), "workspace", source.Conversation.ID, api.HistoryQuery{Limit: 50})
	if err != nil || len(reopened.Turns) != 2 || reopened.Turns[len(reopened.Turns)-1].ID != first.Turn.ID {
		t.Fatalf("reopened page=%+v err=%v", reopened, err)
	}
	secondReq := retryFixture(source, "second-retry")
	secondReq.Turn.RetrySourceTurnID = reopened.Turns[len(reopened.Turns)-1].ID
	second, fresh, err := s.Accept(t.Context(), secondReq, "second-retry")
	if err != nil || !fresh || second.Message.ID != source.Message.ID || second.Turn.RetrySourceTurnID != first.Turn.ID {
		t.Fatalf("second retry=%+v fresh=%v err=%v", second, fresh, err)
	}
	if err = s.Start(t.Context(), "workspace", second.Conversation.ID, second.Turn.ID); err != nil {
		t.Fatal(err)
	}
	proposal := map[string]any{"id": "retry-proposal", "workspaceId": "workspace", "conversationId": second.Conversation.ID, "userId": "owner", "turnId": second.Turn.ID, "status": "pending", "revision": 1}
	if _, err = s.Proposal(t.Context(), api.Request{Operation: "proposal.create", WorkspaceID: "workspace", ConversationID: second.Conversation.ID, Value: encode(proposal)}); err != nil {
		t.Fatal(err)
	}
	if err = s.FailInterrupted(t.Context(), "workspace", second.Conversation.ID, second.Turn.ID); err != nil {
		t.Fatal(err)
	}
	finalPage, err := s.DetailPage(t.Context(), "workspace", source.Conversation.ID, api.HistoryQuery{Limit: 50})
	if err != nil || len(finalPage.Turns) != 3 || finalPage.Turns[2].ID != second.Turn.ID || len(finalPage.Proposals) != 1 || userMessages(t, s, source.Conversation.ID) != 1 {
		t.Fatalf("final page=%+v err=%v", finalPage, err)
	}
}
