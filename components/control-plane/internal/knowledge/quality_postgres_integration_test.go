package knowledge_test

import (
	"errors"
	"testing"
	"time"

	q "github.com/SkyMythos-ai/fusion-harness/libraries/platform/knowledgequality"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestQualityPostgresAtomicRecallOutboxRestartAndPolicyCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate is not idempotent: %v", err)
	}
	prefix := "quality-review-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM knowledge_control.quality_events WHERE id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(t.Context(), `DELETE FROM knowledge_control.recall_evidence WHERE id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(t.Context(), `DELETE FROM knowledge_control.quality_policies WHERE workspace_id=$1`, prefix+"-workspace")
	})
	now := time.Now().UTC().Truncate(time.Microsecond)
	evidence := knowledge.RecallEvidence{Limit: 7, ID: prefix + "-evidence", TaskID: prefix + "-task", SubjectID: prefix + "-user", OrganizationID: prefix + "-org", WorkspaceID: prefix + "-workspace", Query: "atomic recall", AuthorizedKBs: []string{"kb-1"}, IndexVersions: []string{"revision-1"}, Hits: []knowledge.RecallEvidenceHit{{KnowledgeBaseID: "kb-1", DocumentID: "doc-1", ChunkID: "chunk-1", IndexVersion: "revision-1", Rank: 1, Score: .9}}, HitCount: 1, QueriedAt: now}
	event := q.Event{ID: prefix + "-event", Version: 1, Name: "retrieval.completed", At: now, OrganizationID: evidence.OrganizationID, WorkspaceID: evidence.WorkspaceID, TaskID: evidence.TaskID, RunID: evidence.TaskID, SubjectID: evidence.SubjectID, EvidenceID: evidence.ID, Source: "runtime", Outcome: "succeeded", KnowledgeBaseIDs: evidence.AuthorizedKBs}
	if err = repository.SaveRecallQuality(t.Context(), evidence, event); err != nil {
		t.Fatal(err)
	}
	storedEvidence, err := repository.GetRecallEvidence(t.Context(), evidence.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedEvidence.Limit != 7 || storedEvidence.Hits[0].IndexVersion != "revision-1" {
		t.Fatalf("recall SQL mismatch: %#v", storedEvidence)
	}
	sessionEvidence := evidence
	sessionEvidence.ID = prefix + "-session"
	sessionEvidence.TaskID = ""
	sessionEvidence.ConversationID, sessionEvidence.TurnID, sessionEvidence.ExecutionKind = "conversation", "turn", "assistant_chat"
	sessionEvent := event
	sessionEvent.ID, sessionEvent.EvidenceID, sessionEvent.TaskID, sessionEvent.RunID = prefix+"-session-event", sessionEvidence.ID, "", ""
	sessionEvent.ConversationID, sessionEvent.TurnID, sessionEvent.ExecutionKind = sessionEvidence.ConversationID, sessionEvidence.TurnID, sessionEvidence.ExecutionKind
	if err = repository.SaveRecallQuality(t.Context(), sessionEvidence, sessionEvent); err != nil {
		t.Fatal(err)
	}
	assertSessionEvidence := func(id string) {
		t.Helper()
		stored, readErr := repository.GetRecallEvidence(t.Context(), id)
		if readErr != nil || stored.TaskID != "" || stored.ConversationID != "conversation" || stored.TurnID != "turn" || stored.ExecutionKind != "assistant_chat" || stored.Limit != 7 {
			t.Fatalf("session evidence=%+v err=%v", stored, readErr)
		}
	}
	assertSessionEvidence(sessionEvidence.ID)
	standaloneEvidence := sessionEvidence
	standaloneEvidence.ID = prefix + "-session-standalone"
	if err = repository.SaveRecallEvidence(t.Context(), standaloneEvidence); err != nil {
		t.Fatal(err)
	}
	assertSessionEvidence(standaloneEvidence.ID)
	storedEvent, err := repository.GetQualityEvent(t.Context(), sessionEvent.ID)
	if err != nil || storedEvent.ConversationID != "conversation" || storedEvent.TurnID != "turn" || storedEvent.ExecutionKind != "assistant_chat" {
		t.Fatalf("session event=%+v err=%v", storedEvent, err)
	}
	restarted, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := restarted.PendingQualityEvents(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if !containsQualityEvent(pending, event.ID) {
		t.Fatalf("outbox did not survive repository restart: %#v", pending)
	}
	snapshot, err := restarted.MetricQualityEvents(t.Context(), now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if containsQualityEvent(snapshot, event.ID) {
		t.Fatalf("unexported event entered metric snapshot: %#v", snapshot)
	}
	if err = restarted.MarkQualityExported(t.Context(), event.ID); err != nil {
		t.Fatal(err)
	}
	pending, err = restarted.PendingQualityEvents(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if containsQualityEvent(pending, event.ID) {
		t.Fatalf("exported event remained pending: %#v", pending)
	}
	snapshot, err = restarted.MetricQualityEvents(t.Context(), now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !containsQualityEvent(snapshot, event.ID) {
		t.Fatalf("exported event missing from metric snapshot: %#v", snapshot)
	}

	duplicateEvent := event
	duplicateEvent.ID = prefix + "-duplicate-event"
	if _, err = pool.Exec(t.Context(), `INSERT INTO knowledge_control.quality_events(id,workspace_id,task_id,flow_id,evidence_id,subject_id,occurred_at,payload) VALUES($1,$2,$3,'','',$4,$5,$6)`, duplicateEvent.ID, event.WorkspaceID, event.TaskID, event.SubjectID, now, []byte(`{"id":"placeholder"}`)); err != nil {
		t.Fatal(err)
	}
	rolledBack := evidence
	rolledBack.ID = prefix + "-rolled-back-evidence"
	duplicateEvent.EvidenceID = rolledBack.ID
	if err = repository.SaveRecallQuality(t.Context(), rolledBack, duplicateEvent); err == nil {
		t.Fatal("expected duplicate outbox event to roll back recall insert")
	}
	if _, err = repository.GetRecallEvidence(t.Context(), rolledBack.ID); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("recall insert was not atomic, error=%v", err)
	}

	policy := knowledge.QualityPolicy{WorkspaceID: prefix + "-workspace", Enabled: true, AnalysisEnabled: true, Hooks: []knowledge.QualityHook{{Phase: "retrieval.after", Enabled: true}}}
	saved, err := repository.SaveQualityPolicy(t.Context(), policy, 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 1 {
		t.Fatalf("revision=%d want 1", saved.Revision)
	}
	if _, err = repository.SaveQualityPolicy(t.Context(), policy, 0); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("stale create error=%v want ErrRevisionConflict", err)
	}
	saved.Enabled = false
	updated, err := repository.SaveQualityPolicy(t.Context(), saved, 1)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || updated.Enabled {
		t.Fatalf("CAS update mismatch: %#v", updated)
	}
	if _, err = repository.SaveQualityPolicy(t.Context(), saved, 1); !errors.Is(err, knowledge.ErrRevisionConflict) {
		t.Fatalf("stale update error=%v want ErrRevisionConflict", err)
	}
}

func containsQualityEvent(events []q.Event, id string) bool {
	for _, event := range events {
		if event.ID == id {
			return true
		}
	}
	return false
}
