package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const projectSourceRetention = 1024

// 触发器覆盖既有写入口；读投影、重放、心跳和 token 帧不会写项目业务事件。
var projectSourceSchema = []string{
	`CREATE TABLE IF NOT EXISTS project_source_state (
			project TEXT PRIMARY KEY REFERENCES projects(id), last_sequence INTEGER NOT NULL DEFAULT 0)`,
	`CREATE TABLE IF NOT EXISTS project_source_events (
			project TEXT NOT NULL REFERENCES projects(id), sequence INTEGER NOT NULL,
			document BLOB NOT NULL, PRIMARY KEY(project,sequence))`,
	`DROP TRIGGER IF EXISTS project_source_thread_created`,
	`CREATE TRIGGER project_source_thread_created AFTER INSERT ON project_threads BEGIN
			INSERT INTO project_source_state(project,last_sequence) VALUES(NEW.project,0) ON CONFLICT DO NOTHING;
			UPDATE project_source_state SET last_sequence=last_sequence+1 WHERE project=NEW.project;
			INSERT INTO project_source_events(project,sequence,document)
			SELECT NEW.project,last_sequence,json_object('schemaVersion',1,'workspaceId',NEW.workspace,'projectId',NEW.project,
				'parentConversationId',COALESCE(json_extract(NEW.document,'$.parentConversationId'),''),'sequence',last_sequence,'eventId','runner:'||NEW.project||':'||last_sequence,
				'type','thread.created','threadId',NEW.id,'workItemId',COALESCE(json_extract(NEW.document,'$.workItemId'),''),
				'threadRevision',NEW.revision,'executionGeneration',COALESCE(json_extract(NEW.document,'$.executionGeneration'),0),
				'requirementsRevision',COALESCE(json_extract(NEW.document,'$.requirementsRevision'),0),
				'occurredAt',json_extract(NEW.document,'$.createdAt'),'causationId','thread:'||NEW.id||':created')
			FROM project_source_state WHERE project=NEW.project;
			DELETE FROM project_source_events WHERE project=NEW.project AND sequence<=
				(SELECT max(0,last_sequence-1024) FROM project_source_state WHERE project=NEW.project);
		END`,
	`DROP TRIGGER IF EXISTS project_source_thread_changed`,
	`CREATE TRIGGER project_source_thread_changed AFTER UPDATE ON project_threads
		WHEN NEW.document<>OLD.document BEGIN
			INSERT INTO project_source_state(project,last_sequence) VALUES(NEW.project,0) ON CONFLICT DO NOTHING;
			UPDATE project_source_state SET last_sequence=last_sequence+1 WHERE project=NEW.project;
			INSERT INTO project_source_events(project,sequence,document)
			SELECT NEW.project,last_sequence,json_object('schemaVersion',1,'workspaceId',NEW.workspace,'projectId',NEW.project,
				'parentConversationId',COALESCE(json_extract(NEW.document,'$.parentConversationId'),''),'sequence',last_sequence,'eventId','runner:'||NEW.project||':'||last_sequence,
				'type',CASE WHEN NEW.state<>OLD.state THEN 'thread.lifecycle' WHEN json_extract(NEW.document,'$.archived')<>json_extract(OLD.document,'$.archived') THEN 'thread.archived' ELSE 'thread.updated' END,
				'threadId',NEW.id,'workItemId',COALESCE(json_extract(NEW.document,'$.workItemId'),''),
				'threadRevision',NEW.revision,'executionGeneration',COALESCE(json_extract(NEW.document,'$.executionGeneration'),0),
				'requirementsRevision',COALESCE(json_extract(NEW.document,'$.requirementsRevision'),0),
				'occurredAt',json_extract(NEW.document,'$.updatedAt'),'causationId','thread:'||NEW.id||':revision:'||NEW.revision)
			FROM project_source_state WHERE project=NEW.project;
			DELETE FROM project_source_events WHERE project=NEW.project AND sequence<=
				(SELECT max(0,last_sequence-1024) FROM project_source_state WHERE project=NEW.project);
		END`,
	`DROP TRIGGER IF EXISTS project_source_turn_event`,
	`CREATE TRIGGER project_source_turn_event AFTER INSERT ON events
		WHEN json_valid(NEW.document) AND (json_extract(NEW.document,'$.type') IN ('turn.accepted','turn.running','turn.succeeded','turn.failed','turn.canceled','turn.stopped','question.updated')
			OR (json_extract(NEW.document,'$.type')='agent.acp' AND
				json_extract(NEW.document,'$.data.kind') IN ('input_required','question','permission_resolved','tool','completed','failed')))
		BEGIN
			INSERT INTO project_source_state(project,last_sequence)
				SELECT project,0 FROM project_threads WHERE id=NEW.conversation ON CONFLICT DO NOTHING;
			UPDATE project_source_state SET last_sequence=last_sequence+1
				WHERE project=(SELECT project FROM project_threads WHERE id=NEW.conversation);
			INSERT INTO project_source_events(project,sequence,document)
			SELECT th.project,st.last_sequence,json_object('schemaVersion',1,'workspaceId',th.workspace,'projectId',th.project,
				'parentConversationId',th.parent,'sequence',st.last_sequence,'eventId','runner:'||th.project||':'||st.last_sequence,
				'type',CASE WHEN json_extract(NEW.document,'$.type')='agent.acp' THEN 'runtime.'||json_extract(NEW.document,'$.data.kind') ELSE json_extract(NEW.document,'$.type') END,
				'threadId',th.id,'workItemId',COALESCE(json_extract(t.document,'$.workItemId'),''),'threadRevision',th.revision,
				'executionGeneration',COALESCE(json_extract(t.document,'$.executionGeneration'),0),
				'requirementsRevision',COALESCE(json_extract(t.document,'$.requirementsRevision'),0),
				'turnId',NEW.turn,'occurredAt',json_extract(NEW.document,'$.occurredAt'),
				'causationId','turn:'||NEW.turn||':event:'||NEW.sequence)
			FROM project_threads th JOIN project_source_state st ON st.project=th.project
			JOIN turns t ON t.id=NEW.turn WHERE th.id=NEW.conversation;
			DELETE FROM project_source_events WHERE project=(SELECT project FROM project_threads WHERE id=NEW.conversation)
				AND sequence<=(SELECT max(0,last_sequence-1024) FROM project_source_state
					WHERE project=(SELECT project FROM project_threads WHERE id=NEW.conversation));
		END`,
	projectSourceArtifactTrigger("delivery", "project_thread_deliveries", "delivery.recorded"),
	projectSourceArtifactTrigger("review", "project_thread_reviews", "review.recorded"),
}

// initProjectSourceEvents 将业务写入与本地项目游标放在同一 SQLite 事务中。
func (s *Store) initProjectSourceEvents(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, statement := range projectSourceSchema {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize project source events: %w", err)
		}
	}
	return tx.Commit()
}

func projectSourceArtifactTrigger(name, table, eventType string) string {
	return fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS project_source_%s AFTER INSERT ON %s BEGIN
		INSERT INTO project_source_state(project,last_sequence)
			SELECT project,0 FROM project_threads WHERE id=NEW.thread ON CONFLICT DO NOTHING;
		UPDATE project_source_state SET last_sequence=last_sequence+1
			WHERE project=(SELECT project FROM project_threads WHERE id=NEW.thread);
		INSERT INTO project_source_events(project,sequence,document)
		SELECT th.project,st.last_sequence,json_object('schemaVersion',1,'workspaceId',th.workspace,'projectId',th.project,
			'parentConversationId',th.parent,'sequence',st.last_sequence,'eventId','runner:'||th.project||':'||st.last_sequence,
			'type','%s','threadId',th.id,'workItemId',COALESCE(json_extract(th.document,'$.workItemId'),''),
			'threadRevision',th.revision,'executionGeneration',COALESCE(json_extract(NEW.document,'$.executionGeneration'),0),
			'requirementsRevision',COALESCE(json_extract(NEW.document,'$.requirementsRevision'),0),
			'turnId',COALESCE(json_extract(NEW.document,'$.turnId'),''),
			'occurredAt',strftime('%%Y-%%m-%%dT%%H:%%M:%%fZ','now'),'causationId','%s:'||NEW.id)
		FROM project_threads th JOIN project_source_state st ON st.project=th.project WHERE th.id=NEW.thread;
		DELETE FROM project_source_events WHERE project=(SELECT project FROM project_threads WHERE id=NEW.thread)
			AND sequence<=(SELECT max(0,last_sequence-1024) FROM project_source_state
				WHERE project=(SELECT project FROM project_threads WHERE id=NEW.thread));
	END`, name, table, eventType, name)
}

func (s *Store) projectSourceScope(ctx context.Context, q queryer, request api.Request) (api.Project, error) {
	if !validID(request.WorkspaceID) || !validID(request.ProjectID) || !validID(request.ConversationID) {
		return api.Project{}, ErrInvalid
	}
	project, err := s.project(ctx, q, request.WorkspaceID, request.ProjectID, true)
	if err != nil {
		return project, err
	}
	if project.MainConversationID != request.ConversationID {
		return api.Project{}, ErrNotFound
	}
	return project, nil
}

func sourceWatermark(ctx context.Context, q queryer, project string) (uint64, error) {
	var watermark uint64
	err := q.QueryRowContext(ctx, `SELECT last_sequence FROM project_source_state WHERE project=?`, project).Scan(&watermark)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return watermark, err
}

func (s *Store) projectSourceEvents(ctx context.Context, request api.Request) (api.ProjectSourceEvents, error) {
	result := api.ProjectSourceEvents{SchemaVersion: 1, Events: []api.ProjectSourceEvent{}}
	if request.Limit < 0 || request.Limit > 1000 {
		return result, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.projectSourceScope(ctx, tx, request); err != nil {
		return result, err
	}
	result.Watermark, err = sourceWatermark(ctx, tx, request.ProjectID)
	if err != nil {
		return result, err
	}
	if err := fillSourcePage(ctx, tx, request, &result); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func fillSourcePage(ctx context.Context, tx *sql.Tx, request api.Request, result *api.ProjectSourceEvents) error {
	retainedAfter := uint64(0)
	if result.Watermark > projectSourceRetention {
		retainedAfter = result.Watermark - projectSourceRetention
	}
	if request.AfterCursor < retainedAfter || request.AfterCursor > result.Watermark {
		result.ResetRequired, result.NextCursor = true, result.Watermark
		return nil
	}
	limit := request.Limit
	if limit == 0 {
		limit = 100
	}
	var err error
	result.Events, result.ResetRequired, err = readSourcePage(ctx, tx, request, limit, result.Watermark)
	if err != nil {
		return err
	}
	if result.ResetRequired {
		result.Events, result.NextCursor = []api.ProjectSourceEvent{}, result.Watermark
		return nil
	}
	result.NextCursor = request.AfterCursor
	if len(result.Events) > 0 {
		result.NextCursor = result.Events[len(result.Events)-1].Sequence
	}
	return nil
}

func readSourcePage(ctx context.Context, tx *sql.Tx, request api.Request, limit int, watermark uint64) (events []api.ProjectSourceEvent, reset bool, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM project_source_events WHERE project=? AND sequence>? ORDER BY sequence LIMIT ?`, request.ProjectID, request.AfterCursor, limit)
	if err != nil {
		return nil, false, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	events = []api.ProjectSourceEvent{}
	expected := request.AfterCursor + 1
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			break
		}
		var event api.ProjectSourceEvent
		if json.Unmarshal(raw, &event) != nil || !validSourcePageEvent(event, request, expected) {
			reset = true
			break
		}
		events = append(events, event)
		expected++
	}
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		return nil, false, err
	}
	if len(events) < limit && expected <= watermark {
		reset = true
	}
	return events, reset, nil
}

func validSourcePageEvent(event api.ProjectSourceEvent, request api.Request, expected uint64) bool {
	return event.SchemaVersion == 1 && event.Sequence == expected && event.EventID != "" && !event.OccurredAt.IsZero() &&
		event.WorkspaceID == request.WorkspaceID && event.ProjectID == request.ProjectID
}
