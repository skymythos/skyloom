package agentconversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/convtitle"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"golang.org/x/sync/semaphore"
	"modernc.org/sqlite"
)

var (
	ErrInvalid     = errors.New("invalid")
	ErrNotFound    = errors.New("not_found")
	ErrConflict    = errors.New("conflict")
	ErrActive      = errors.New("turn_active")
	ErrForbidden   = errors.New("forbidden")
	ErrUnavailable = errors.New("unavailable")
)

type Store struct {
	purgeMu               sync.Mutex
	purgeWorkspace        ProjectPurgeWorkspace
	cancelPurgeExecutions func(context.Context, ProjectPurgePlan) error
	waitPurgeExecutions   func(context.Context, ProjectPurgePlan) error
	threadTasks           projectThreadTasks
	stopSidecars          func(context.Context, string, string) error
	db                    *sql.DB
	stateChanges          *stateChangeWake
	owner, root           string
	journal               *journalBinding
	journalHandle         *sessionjournal.Journal
	journalMu             sync.Mutex
	projectRootMu         sync.RWMutex
	projectRoot           ProjectRootResolver
	projectMemoryMu       sync.RWMutex
	projectMemory         projectmemory.Backend
	threadMu              *semaphore.Weighted
	threadWorkspace       ThreadWorkspace
	sourceEpoch           string
}

func Open(root, owner string) (*Store, error) {
	if owner == "" || !filepath.IsAbs(root) {
		return nil, ErrInvalid
	}
	if err := registerConversationListTime(); err != nil {
		return nil, err
	}
	if err := validateStoreRoot(root); err != nil {
		return nil, err
	}
	path := filepath.Join(root, "conversations.sqlite")
	existing, err := preflightDatabaseFile(path, owner)
	if err != nil {
		return nil, err
	}
	connector, err := sqlite.NewConnector(path)
	if err != nil {
		return nil, err
	}
	return openValidatedStore(root, owner, existing, connector)
}

func openValidatedStore(root, owner string, existing bool, connector driver.Connector) (*Store, error) {
	wake := newStateChangeWake()
	binding := newJournalBinding()
	db := sql.OpenDB(stateConnector{Connector: connector, wake: wake, journal: binding})
	db.SetMaxOpenConns(1)
	s := &Store{db: db, stateChanges: wake, owner: owner, root: root, journal: binding, threadMu: semaphore.NewWeighted(1)}
	opened := false
	defer func() {
		if opened {
			return
		}
		_ = s.journal.closeBinding()
		_ = db.Close()
		_ = s.closeJournalResources()
	}()
	if err := s.bootstrap(existing); err != nil {
		return nil, err
	}
	opened = true
	return s, nil
}

// bootstrap 在取得 writer 锁后完成建表、恢复与日志启用。任何一个失败都返回给
// openValidatedStore 的统一清理，避免半初始化 Store 泄漏锁或连接。
func (s *Store) bootstrap(existing bool) error {
	ctx := context.Background()
	if err := s.validateJournalLocation(); err != nil {
		return err
	}
	if err := s.openJournal(ctx); err != nil {
		return err
	}
	if err := s.verifyExistingOwner(ctx, existing); err != nil {
		return err
	}
	if err := s.initJournalProjection(ctx); err != nil {
		return err
	}
	if err := s.installJournalProjection(ctx); err != nil {
		return err
	}
	s.journal.enable(s.journalHandle)
	return nil
}

func (s *Store) verifyExistingOwner(ctx context.Context, existing bool) error {
	if !existing {
		return nil
	}
	var saved string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key='owner'`).Scan(&saved); err != nil || saved != s.owner {
		return ErrForbidden
	}
	return nil
}

// initJournalProjection 建表后恢复投影；重放期间禁用了历史触发器，需要再次初始化。
func (s *Store) initJournalProjection(ctx context.Context) error {
	if err := s.initSchema(ctx); err != nil {
		return err
	}
	if err := s.prepareJournalProjection(ctx); err != nil {
		return err
	}
	replayed, err := s.restoreJournalProjection(ctx)
	if err != nil {
		return err
	}
	if !replayed {
		return nil
	}
	return s.initSchema(ctx)
}

func validateStoreRoot(root string) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	for path := root; path != filepath.Dir(path); path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return ErrInvalid
		}
	}
	return nil
}

// preflightDatabaseFile 在任何写入前用只读连接核对存量数据库 owner。
func preflightDatabaseFile(path, owner string) (bool, error) {
	existing, err := databaseFileExists(path)
	if err != nil || !existing {
		return existing, err
	}
	if err = verifyReadOnlyOwner(path, owner); err != nil {
		return false, err
	}
	return true, nil
}

func databaseFileExists(path string) (bool, error) {
	existing := false
	for _, suffix := range []string{"", "-wal", "-shm"} {
		st, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if !st.Mode().IsRegular() {
			return false, ErrInvalid
		}
		if suffix == "" {
			existing = true
		}
	}
	return existing, nil
}

func verifyReadOnlyOwner(path, owner string) error {
	readonly, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return err
	}
	var saved string
	err = readonly.QueryRow(`SELECT value FROM metadata WHERE key='owner'`).Scan(&saved)
	_ = readonly.Close()
	if err != nil || saved != owner {
		return ErrForbidden
	}
	return nil
}

// projectionSchema 是权威日志可重建的全部 SQLite 投影 DDL；不含行的业务事实。
var projectionSchema = []string{
	`PRAGMA busy_timeout=5000`, `PRAGMA foreign_keys=ON`, `PRAGMA journal_mode=WAL`, `PRAGMA synchronous=NORMAL`,
	`CREATE TABLE IF NOT EXISTS queue_controls(conversation TEXT PRIMARY KEY REFERENCES conversations(id),revision INTEGER NOT NULL DEFAULT 1,paused INTEGER NOT NULL DEFAULT 0,editing TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE IF NOT EXISTS metadata (key TEXT PRIMARY KEY,value TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS conversations (id TEXT PRIMARY KEY,workspace TEXT NOT NULL,document BLOB NOT NULL,deleted INTEGER NOT NULL DEFAULT 0)`,
	`CREATE INDEX IF NOT EXISTS conversation_workspace ON conversations(workspace,deleted)`,
	`CREATE TABLE IF NOT EXISTS messages (id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),document BLOB NOT NULL,ordinal INTEGER NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS message_conversation ON messages(conversation,ordinal)`,
	`CREATE INDEX IF NOT EXISTS message_history ON messages(conversation,ordinal,id)`,
	`CREATE TABLE IF NOT EXISTS turns (id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),document BLOB NOT NULL,status TEXT NOT NULL,ordinal INTEGER NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS turn_conversation ON turns(conversation,ordinal)`,
	`CREATE INDEX IF NOT EXISTS turn_active_conversation ON turns(conversation,status)`,
	`CREATE TABLE IF NOT EXISTS native_projections (turn TEXT PRIMARY KEY REFERENCES turns(id) ON DELETE CASCADE,document BLOB NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS events (cursor INTEGER PRIMARY KEY AUTOINCREMENT,conversation TEXT NOT NULL REFERENCES conversations(id),turn TEXT NOT NULL,sequence INTEGER NOT NULL,document BLOB NOT NULL,UNIQUE(turn,sequence))`,
	`CREATE INDEX IF NOT EXISTS event_conversation ON events(conversation,cursor)`,
	`DROP INDEX IF EXISTS event_observation`,
	`DROP INDEX IF EXISTS event_native_sequence`,
	`CREATE INDEX IF NOT EXISTS event_observation_valid ON events(conversation,json_extract(document,'$.type'),json_extract(document,'$.data.kind'),cursor) WHERE json_valid(document)`,
	`CREATE INDEX IF NOT EXISTS event_native_sequence_valid ON events(turn,json_extract(document,'$.type'),json_extract(document,'$.data.sequence')) WHERE json_valid(document)`,
	`CREATE INDEX IF NOT EXISTS event_invalid_json ON events(conversation,turn) WHERE NOT json_valid(document)`,
	`CREATE TABLE IF NOT EXISTS learning_outbox (turn TEXT PRIMARY KEY REFERENCES turns(id),delivered INTEGER NOT NULL DEFAULT 0,polled_at INTEGER NOT NULL DEFAULT 0)`,
	`CREATE TABLE IF NOT EXISTS requests (workspace TEXT NOT NULL,key TEXT NOT NULL,digest TEXT NOT NULL,conversation TEXT NOT NULL REFERENCES conversations(id),response BLOB NOT NULL,PRIMARY KEY(workspace,key))`,
	`CREATE TABLE IF NOT EXISTS collaboration (id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),kind TEXT NOT NULL,revision INTEGER NOT NULL,document BLOB NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS collaboration_conversation ON collaboration(conversation,kind)`,
	`CREATE TABLE IF NOT EXISTS collaboration_receipts (id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),document BLOB NOT NULL,batch TEXT NOT NULL DEFAULT '',disposition TEXT NOT NULL DEFAULT 'pending')`,
	`CREATE INDEX IF NOT EXISTS collaboration_receipts_pending ON collaboration_receipts(disposition,conversation)`,
	`CREATE TABLE IF NOT EXISTS collaboration_batches (id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),document BLOB NOT NULL,turn TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE IF NOT EXISTS collaboration_stops (conversation TEXT PRIMARY KEY REFERENCES conversations(id),ordinal INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS commands (workspace TEXT NOT NULL,key TEXT NOT NULL,digest TEXT NOT NULL,response BLOB NOT NULL,PRIMARY KEY(workspace,key))`,
	`CREATE TABLE IF NOT EXISTS user_questions (id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),turn TEXT NOT NULL,workspace TEXT NOT NULL,state TEXT NOT NULL,wait_state TEXT NOT NULL,expires_at INTEGER NOT NULL,created_at INTEGER NOT NULL,document BLOB NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS user_questions_conversation ON user_questions(workspace,conversation,created_at)`,
	`CREATE INDEX IF NOT EXISTS user_questions_expiry ON user_questions(state,expires_at)`,
	`CREATE TABLE IF NOT EXISTS user_question_commands (workspace TEXT NOT NULL,key TEXT NOT NULL,digest TEXT NOT NULL,question TEXT NOT NULL REFERENCES user_questions(id),response BLOB NOT NULL,PRIMARY KEY(workspace,key))`,
	`CREATE TABLE IF NOT EXISTS permission_requests (id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),turn TEXT NOT NULL,workspace TEXT NOT NULL,state TEXT NOT NULL,wait_state TEXT NOT NULL,created_at INTEGER NOT NULL,document BLOB NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS permission_requests_turn ON permission_requests(conversation,turn,state)`,
	`CREATE TABLE IF NOT EXISTS permission_commands (workspace TEXT NOT NULL,key TEXT NOT NULL,digest TEXT NOT NULL,permission TEXT NOT NULL,response BLOB NOT NULL,PRIMARY KEY(workspace,key))`,
	`CREATE TABLE IF NOT EXISTS thread_pass_states (turn TEXT PRIMARY KEY REFERENCES turns(id) ON DELETE CASCADE,conversation TEXT NOT NULL REFERENCES conversations(id),workspace TEXT NOT NULL,resume_pending INTEGER NOT NULL DEFAULT 0,document BLOB NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS thread_pass_states_resume ON thread_pass_states(workspace,resume_pending)`,
	`CREATE TABLE IF NOT EXISTS member_invocations (invocation_id TEXT PRIMARY KEY,execution_id TEXT NOT NULL UNIQUE,workspace TEXT NOT NULL,conversation TEXT NOT NULL REFERENCES conversations(id),parent_turn_id TEXT NOT NULL,member_id TEXT NOT NULL,role_release_ref TEXT NOT NULL,request_digest TEXT NOT NULL,native_session_id TEXT NOT NULL DEFAULT '',state TEXT NOT NULL,result_json BLOB NOT NULL,resume_pending INTEGER NOT NULL DEFAULT 0,revision INTEGER NOT NULL DEFAULT 1,updated_at INTEGER NOT NULL,document BLOB NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS member_invocations_execution ON member_invocations(workspace,conversation,execution_id)`,
	`CREATE INDEX IF NOT EXISTS member_invocations_reconcile ON member_invocations(workspace,state,resume_pending)`,
	`CREATE TABLE IF NOT EXISTS project_purges (project TEXT PRIMARY KEY,workspace TEXT NOT NULL,key TEXT NOT NULL,digest TEXT NOT NULL,state TEXT NOT NULL,document BLOB NOT NULL,UNIQUE(workspace,key))`,
	`CREATE TABLE IF NOT EXISTS projects (id TEXT PRIMARY KEY,workspace TEXT NOT NULL,document BLOB NOT NULL,archived INTEGER NOT NULL DEFAULT 0)`,
	`CREATE INDEX IF NOT EXISTS project_workspace ON projects(workspace,archived)`,
	`CREATE TABLE IF NOT EXISTS project_commands (workspace TEXT NOT NULL,key TEXT NOT NULL,operation TEXT NOT NULL,digest TEXT NOT NULL,response BLOB NOT NULL,PRIMARY KEY(workspace,key))`,
	`CREATE TABLE IF NOT EXISTS session_journal_state(id INTEGER PRIMARY KEY CHECK(id=1),generation TEXT NOT NULL DEFAULT '',applied INTEGER NOT NULL DEFAULT -1,baseline INTEGER NOT NULL DEFAULT -1)`,
	`INSERT INTO session_journal_state(id,generation,applied,baseline) VALUES(1,'',-1,-1) ON CONFLICT DO NOTHING`,
}

func execStatementsTx(ctx context.Context, db *sql.DB, statements []string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range statements {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// initSchema 建立投影表、业务触发器与确定性 backfill。journal 未启用时写入不透传日志；
// 重放后再次调用可恢复被临时移除的业务触发器。
func (s *Store) initSchema(ctx context.Context) error {
	if len(projectionSchema) > 4 {
		for _, stmt := range projectionSchema[:4] {
			if _, err := s.db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		if err := execStatementsTx(ctx, s.db, projectionSchema[4:]); err != nil {
			return err
		}
	}
	for _, initialize := range []func(context.Context) error{
		s.initProjectClones, s.initThreads, s.initProjectDispatch, s.initMainInputs, s.initStateChanges, s.initStateWakes,
		s.initLearningPollColumn, s.initProjectionOwner, s.initObservability,
	} {
		if err := initialize(ctx); err != nil {
			return err
		}
	}
	if err := os.Chmod(s.databasePath(), 0600); err != nil {
		return err
	}
	return s.initPurgeGuards(ctx)
}

func (s *Store) initLearningPollColumn(ctx context.Context) error {
	// 旧本地 Store 已存在 learning_outbox 时补公平轮转列，保留所有未投递引用。
	var learningPollColumn int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('learning_outbox') WHERE name='polled_at'`).Scan(&learningPollColumn); err != nil {
		return err
	}
	if learningPollColumn == 0 {
		_, err := s.db.ExecContext(ctx, `ALTER TABLE learning_outbox ADD COLUMN polled_at INTEGER NOT NULL DEFAULT 0`)
		return err
	}
	return nil
}

func (s *Store) initProjectionOwner(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES('owner',?) ON CONFLICT DO NOTHING`, s.owner); err != nil {
		return err
	}
	var saved string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key='owner'`).Scan(&saved); err != nil || saved != s.owner {
		return ErrForbidden
	}
	return nil
}

// Close 关闭存储并唤醒长等待，使其及时返回关闭错误而不是占用完整空闲窗口。
func (s *Store) Close() error {
	_ = s.journal.closeBinding()
	err := s.db.Close()
	s.stateChanges.signal()
	if closeErr := s.closeJournalResources(); err == nil {
		err = closeErr
	}
	return err
}
func encode(v any) []byte { b, _ := json.Marshal(v); return b }
func digest(v any) string { sum := sha256.Sum256(encode(v)); return hex.EncodeToString(sum[:]) }
func validID(v string) bool {
	return len(v) > 0 && len(v) <= 200 && !strings.ContainsAny(v, "/\\\x00\n\r")
}

func firstMessageTitle(value string) string {
	return convtitle.FirstMessage(value)
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) conversation(ctx context.Context, q queryer, ws, id string) (api.Conversation, error) {
	var b []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM conversations WHERE id=? AND workspace=? AND deleted=0`, id, ws).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Conversation{}, missingPurgeConversation(ctx, q, ws, id)
	}
	if err != nil {
		return api.Conversation{}, err
	}
	var c api.Conversation
	if json.Unmarshal(b, &c) != nil || c.UserID != s.owner || c.Type != "agent_session" {
		return c, ErrForbidden
	}
	if c.ProjectID != "" {
		if _, err = s.project(ctx, q, ws, c.ProjectID, true); err != nil {
			return c, err
		}
	}
	clearDerivedConversationFields(&c)
	return c, nil
}
func (s *Store) List(ctx context.Context, ws string) ([]api.Conversation, error) {
	if !validID(ws) {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, listConversationsSQL, ws)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanConversationListRows(rows)
}
func (s *Store) Binding(ctx context.Context, ws, id string) (api.Conversation, error) {
	return s.conversation(ctx, s.db, ws, id)
}

// Prepare records an empty Agent Session. Unlike Accept it creates no message,
// Turn, request record, or executor work. The deterministic conversation ID is
// supplied by the Control Plane idempotency boundary.
func (s *Store) Prepare(ctx context.Context, conversation api.Conversation) (api.Conversation, error) {
	clearDerivedConversationFields(&conversation)
	conversation.LastMessagePreview = ""
	if !validProjectRole(conversation) {
		return api.Conversation{}, ErrInvalid
	}
	if !validRepositoryBindings(conversation.Repositories) || !validLocalDirectoryBindings(conversation.LocalDirectories) || conversation.ProjectID != "" && (len(conversation.Repositories) > 0 || len(conversation.LocalDirectories) > 0) {
		return api.Conversation{}, ErrInvalid
	}
	if conversation.UserID != s.owner || !validID(conversation.ID) || !validID(conversation.WorkspaceID) || conversation.Type != "agent_session" || !registeredRuntime(conversation.RuntimeID) || conversation.ActionMode != "automatic" && conversation.ActionMode != "smart_approval" && conversation.ActionMode != "confirm_each" || conversation.ActionModeRevision == 0 || conversation.EnvironmentGeneration == 0 {
		return api.Conversation{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Conversation{}, err
	}
	defer tx.Rollback()
	if err = s.writableThread(ctx, tx, conversation.WorkspaceID, conversation.ID); err != nil {
		return api.Conversation{}, err
	}
	var saved []byte
	err = tx.QueryRowContext(ctx, `SELECT document FROM conversations WHERE id=? AND deleted=0`, conversation.ID).Scan(&saved)
	if err == nil {
		var existing api.Conversation
		if json.Unmarshal(saved, &existing) != nil || existing.UserID != s.owner || existing.WorkspaceID != conversation.WorkspaceID || existing.ProjectID != conversation.ProjectID || existing.Type != conversation.Type || existing.RuntimeID != conversation.RuntimeID || existing.AgentBotID != conversation.AgentBotID || existing.AgentBotRevision != conversation.AgentBotRevision || existing.EnvironmentGeneration != conversation.EnvironmentGeneration || digest(existing.Repositories) != digest(conversation.Repositories) || digest(existing.LocalDirectories) != digest(conversation.LocalDirectories) {
			return api.Conversation{}, ErrConflict
		}
		if existing.ProjectID != "" {
			project, projectErr := s.project(ctx, tx, existing.WorkspaceID, existing.ProjectID, true)
			if projectErr != nil {
				return api.Conversation{}, projectErr
			}
			if !samePreparedProjectRole(existing, conversation, project) {
				return api.Conversation{}, ErrConflict
			}
			if project.MainConversationID == existing.ID {
				if err = s.bindDiscussionParents(ctx, tx, existing); err != nil {
					return api.Conversation{}, err
				}
			}
		} else if existing.ProjectRole != conversation.ProjectRole {
			return api.Conversation{}, ErrConflict
		}
		if existing.Archived {
			return api.Conversation{}, ErrConflict
		}
		return existing, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return api.Conversation{}, err
	}
	if conversation.ThreadID != "" {
		return api.Conversation{}, ErrInvalid
	}
	if conversation.ProjectID != "" {
		project, projectErr := s.project(ctx, tx, conversation.WorkspaceID, conversation.ProjectID, false)
		if projectErr != nil {
			return api.Conversation{}, projectErr
		}
		if conversation.ProjectRole != "discussion" && isProjectKind(project.Kind) && project.MainConversationID != "" {
			main, mainErr := s.conversation(ctx, tx, conversation.WorkspaceID, project.MainConversationID)
			if mainErr != nil {
				return api.Conversation{}, mainErr
			}
			if main.RuntimeID != conversation.RuntimeID {
				return api.Conversation{}, ErrConflict
			}
			if err = s.bindDiscussionParents(ctx, tx, main); err != nil {
				return api.Conversation{}, err
			}
			return main, tx.Commit()
		}
		if conversation.ProjectRole != "discussion" && isProjectKind(project.Kind) {
			if _, err = bindProjectMain(ctx, tx, project, conversation); err != nil {
				return api.Conversation{}, err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, conversation.ID, conversation.WorkspaceID, encode(conversation)); err != nil {
		return api.Conversation{}, ErrConflict
	}
	if err = s.bindDiscussionParents(ctx, tx, conversation); err != nil {
		return api.Conversation{}, err
	}
	if err = s.insertDiscussion(ctx, tx, conversation); err != nil {
		return api.Conversation{}, err
	}
	return conversation, tx.Commit()
}
func (s *Store) Find(ctx context.Context, ws, key string) (api.Acceptance, error) {
	var b []byte
	err := s.db.QueryRowContext(ctx, `SELECT r.response FROM requests r JOIN conversations c ON c.id=r.conversation WHERE r.workspace=? AND r.key=? AND c.deleted=0`, ws, key).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Acceptance{}, ErrNotFound
	}
	if err != nil {
		return api.Acceptance{}, err
	}
	var a api.Acceptance
	err = json.Unmarshal(b, &a)
	return a, err
}
func (s *Store) Accept(ctx context.Context, in api.Accept, key string) (api.Acceptance, bool, error) {
	c, m, t := in.Conversation, in.Message, in.Turn
	m.MainInput = nil
	m.InputID, m.NativeSequence, t.MainInputStop = "", 0, false
	m.ThreadReferences = nil
	m.Content, m.ContentRevision = nil, 0
	if reservedProjectThreadAction(m.Action) {
		return api.Acceptance{}, false, ErrInvalid
	}
	if !validProjectRole(c) {
		return api.Acceptance{}, false, ErrInvalid
	}
	clearDerivedConversationFields(&c)
	c.LastMessagePreview = ""
	if c.UserID != s.owner || t.UserID != s.owner {
		return api.Acceptance{}, false, ErrForbidden
	}
	if !validID(c.ID) || !validID(c.WorkspaceID) || !validID(m.ID) || !validID(t.ID) || key == "" || len(key) > 200 || c.Type != "agent_session" || (m.Role != "user" && (in.CollaborationBatchID == "" || m.Role != "system" || m.Action != "collaboration_receipt")) || strings.TrimSpace(m.Text) == "" || len(m.Text) > 32<<10 || m.ConversationID != c.ID || t.ConversationID != c.ID || t.WorkspaceID != c.WorkspaceID || t.MessageID != m.ID || m.TurnID != t.ID || !registeredRuntime(c.RuntimeID) {
		return api.Acceptance{}, false, ErrInvalid
	}
	if c.ActionMode != "automatic" && c.ActionMode != "smart_approval" && c.ActionMode != "confirm_each" {
		return api.Acceptance{}, false, ErrInvalid
	}
	if in.ActionMode != "" && in.ActionMode != "automatic" && in.ActionMode != "smart_approval" && in.ActionMode != "confirm_each" {
		return api.Acceptance{}, false, ErrInvalid
	}
	if in.CollaborationBatchID != "" && (in.CreateConversation || t.RetrySourceTurnID != "" || m.Role != "system" || in.ThreadSourceTurnID != "" || in.ThreadWorkItemID != "" || in.ThreadOperationRevision != 0) {
		return api.Acceptance{}, false, ErrInvalid
	}
	if t.RetrySourceTurnID != "" && (in.CreateConversation || !validID(t.RetrySourceTurnID)) {
		return api.Acceptance{}, false, ErrInvalid
	}
	fingerprint := t.RequestSHA256
	if len(fingerprint) != 64 {
		return api.Acceptance{}, false, ErrInvalid
	}
	if in.UserThreadContinuation != nil {
		if in.CreateConversation || m.Role != "user" || in.CollaborationBatchID != "" || in.ThreadSourceTurnID != "" || in.ThreadWorkItemID != "" || in.ThreadOperationRevision != 0 {
			return api.Acceptance{}, false, ErrConflict
		}
		fingerprint = digest([]any{fingerprint, in.UserThreadContinuation})
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Acceptance{}, false, err
	}
	defer tx.Rollback()
	var prior, d string
	err = tx.QueryRowContext(ctx, `SELECT digest,response FROM requests WHERE workspace=? AND key=?`, c.WorkspaceID, key).Scan(&d, &prior)
	if err == nil {
		if d != fingerprint {
			return api.Acceptance{}, false, ErrConflict
		}
		var a api.Acceptance
		err = json.Unmarshal([]byte(prior), &a)
		if err == nil && in.ActionMode != "" && a.Conversation.ActionMode != in.ActionMode {
			return api.Acceptance{}, false, ErrConflict
		}
		if err == nil && a.MainInput != nil && (a.Message.Text != m.Text || digest(a.Message.SkillReferences) != digest(m.SkillReferences)) {
			return api.Acceptance{}, false, ErrConflict
		}
		if err == nil && (digest(a.Turn.Model) != digest(t.Model) || a.Conversation.RuntimeID != c.RuntimeID || a.Conversation.ProjectRole != c.ProjectRole || (in.CollaborationBatchID == "" && (a.Turn.ThreadSourceTurnID != in.ThreadSourceTurnID || a.Turn.ThreadSourceMessageID != in.ThreadSourceMessageID)) || !sameManagedThreadAcceptance(a.Turn, in)) {
			return api.Acceptance{}, false, ErrConflict
		}
		return a, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return api.Acceptance{}, false, err
	}
	dispatch, err := s.checkDispatchAdmission(ctx, tx, in, key)
	if err != nil {
		return api.Acceptance{}, false, err
	}
	if err = s.threadWritable(ctx, tx, c.WorkspaceID, c.ID, true); err != nil {
		return api.Acceptance{}, false, err
	}
	if err = checkThreadAdmission(ctx, tx, c.WorkspaceID, key); err != nil {
		return api.Acceptance{}, false, err
	}
	if c.ProjectID != "" {
		// 归档只阻止创建新的项目会话；既有会话继续运行，避免归档破坏活动 Turn。
		if _, err = s.project(ctx, tx, c.WorkspaceID, c.ProjectID, !in.CreateConversation); err != nil {
			return api.Acceptance{}, false, err
		}
	}
	if in.CreateConversation {
		if !validRepositoryBindings(c.Repositories) || !validLocalDirectoryBindings(c.LocalDirectories) || c.ProjectID != "" && (len(c.Repositories) > 0 || len(c.LocalDirectories) > 0) {
			return api.Acceptance{}, false, ErrInvalid
		}
		if c.ProjectID != "" {
			project, e := s.project(ctx, tx, c.WorkspaceID, c.ProjectID, false)
			if e != nil {
				return api.Acceptance{}, false, e
			}
			if c.ProjectRole != "discussion" && isProjectKind(project.Kind) {
				if _, e = bindProjectMain(ctx, tx, project, c); e != nil {
					return api.Acceptance{}, false, e
				}
			}
		}
		if c.ThreadID != "" {
			return api.Acceptance{}, false, ErrInvalid
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, c.ID, c.WorkspaceID, encode(c)); err != nil {
			return api.Acceptance{}, false, ErrConflict
		}
		if err = s.bindDiscussionParents(ctx, tx, c); err != nil {
			return api.Acceptance{}, false, err
		}
		if err = s.insertDiscussion(ctx, tx, c); err != nil {
			return api.Acceptance{}, false, err
		}
	} else {
		old, e := s.conversation(ctx, tx, c.WorkspaceID, c.ID)
		if e != nil {
			return api.Acceptance{}, false, e
		}
		if old.RuntimeID != c.RuntimeID {
			if c.RuntimeID == "" || old.ThreadID != "" || old.ParentConversationID != "" || (old.ProjectID != "" && old.ProjectRole != "discussion") {
				return api.Acceptance{}, false, ErrConflict
			}
			var turnCount int
			if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE conversation=?`, c.ID).Scan(&turnCount); err != nil {
				return api.Acceptance{}, false, err
			}
			if turnCount > 0 {
				return api.Acceptance{}, false, ErrConflict
			}
			old.RuntimeID = c.RuntimeID
		}
		if old.ProjectID != c.ProjectID || old.ProjectRole != c.ProjectRole {
			return api.Acceptance{}, false, ErrConflict
		}
		if old.Archived {
			return api.Acceptance{}, false, ErrConflict
		}
		c = old
		// A prepared conversation deliberately begins with the neutral title.
		// Only its first real user message may replace it; a renamed or already
		// populated conversation always keeps its existing title.
		if convtitle.IsDefault(c.Title) && m.Role == "user" && t.RetrySourceTurnID == "" {
			var messageCount int
			if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE conversation=?`, c.ID).Scan(&messageCount); err != nil {
				return api.Acceptance{}, false, err
			}
			if messageCount == 0 {
				c.Title = firstMessageTitle(m.Text)
			}
		}
	}
	modeChanged := in.ActionMode != "" && c.ActionMode != in.ActionMode
	if modeChanged {
		c.ActionMode = in.ActionMode
		c.ActionModeRevision++
	}
	if enabled, _ := ctx.Value(mainInputAdmissionKey{}).(bool); enabled {
		joined, handled, inputErr := s.acceptMainInputTx(ctx, tx, c, m, t, key, fingerprint, modeChanged)
		if inputErr != nil || handled {
			return joined, false, inputErr
		}
	}
	personal := personalChatTurn(t)
	if err = checkPersonalChatAdmission(ctx, tx, c, personal); err != nil {
		return api.Acceptance{}, false, err
	}
	t.Instructions, err = s.freezeThreadInstructions(ctx, tx, c, t.Instructions)
	if err == nil && t.RetrySourceTurnID == "" {
		t.Instructions, err = s.freezeProjectMemory(ctx, tx, c, t.Instructions, m.Text)
	}
	if err != nil {
		return api.Acceptance{}, false, err
	}
	t.ThreadWorkItemID, t.ThreadOperationRevision = in.ThreadWorkItemID, in.ThreadOperationRevision
	if in.UserThreadContinuation != nil {
		err = s.acceptUserThreadContinuation(ctx, tx, c, *in.UserThreadContinuation)
		t.ThreadSourceTurnID = ""
	} else if in.CollaborationBatchID == "" {
		t.ThreadSourceTurnID, err = s.acceptThreadSource(ctx, tx, c, in.ThreadSourceTurnID, in.ThreadWorkItemID, in.ThreadOperationRevision)
	}
	if err != nil {
		return api.Acceptance{}, false, err
	}
	if c.ThreadID != "" {
		t.ThreadSourceMessageID, err = s.verifiedSourceMessage(ctx, tx, c.WorkspaceID, c.ParentConversationID, t.ThreadSourceTurnID, in.ThreadSourceMessageID)
		if err != nil {
			return api.Acceptance{}, false, err
		}
		th, e := s.thread(ctx, tx, c.WorkspaceID, c.ID)
		if e != nil {
			return api.Acceptance{}, false, e
		}
		t.WorkItemID, t.RequirementsRevision, t.ExecutionGeneration = th.WorkItemID, th.RequirementsRevision, th.ExecutionGeneration
	}
	if err = s.resetThreadReview(ctx, tx, c); err != nil {
		return api.Acceptance{}, false, err
	}
	t.CollaborationRootTurnID = ""
	if in.CollaborationBatchID != "" {
		if err = s.acceptCollaborationBatch(ctx, tx, c, &m, &t, in.CollaborationBatchID); err != nil {
			return api.Acceptance{}, false, err
		}
	}
	// 只有已验证的派发来源或已消费的系统批次能够继续关闭会话；用户续聊仍被拒绝。
	if err = s.threadWritable(ctx, tx, c.WorkspaceID, c.ID, t.ThreadSourceTurnID != "" || in.CollaborationBatchID != ""); err != nil {
		return api.Acceptance{}, false, err
	}
	if t.RetrySourceTurnID != "" {
		// 在同一事务中校验最后一个失败轮次并复用其用户消息，避免重试变成新输入。
		var original []byte
		var sourceOrdinal int64
		err = tx.QueryRowContext(ctx, `SELECT m.ordinal,m.document FROM turns source
			JOIN messages m ON m.id=json_extract(source.document,'$.messageId') AND m.conversation=source.conversation
			WHERE source.id=? AND source.conversation=? AND source.status='failed'
			AND NOT EXISTS (SELECT 1 FROM turns active WHERE active.conversation=source.conversation AND active.status IN ('queued','running'))
			AND NOT EXISTS (SELECT 1 FROM turns later WHERE later.conversation=source.conversation AND later.ordinal>source.ordinal)
			AND NOT EXISTS (SELECT 1 FROM turns retry WHERE json_extract(retry.document,'$.retrySourceTurnId')=source.id)
			AND NOT EXISTS (SELECT 1 FROM messages later WHERE later.conversation=m.conversation AND later.ordinal>m.ordinal AND json_extract(later.document,'$.role')='user')`, t.RetrySourceTurnID, c.ID).Scan(&sourceOrdinal, &original)
		if errors.Is(err, sql.ErrNoRows) {
			return api.Acceptance{}, false, ErrConflict
		}
		if err != nil {
			return api.Acceptance{}, false, err
		}
		var source api.Message
		if json.Unmarshal(original, &source) != nil || source.Role != "user" || source.Text != m.Text || !sameRetrySkills(source.SkillReferences, m.SkillReferences) || c.ContextStartAt != nil && source.CreatedAt.Before(*c.ContextStartAt) {
			return api.Acceptance{}, false, ErrConflict
		}
		source.Ordinal = sourceOrdinal
		m = source
		t.MessageID = source.ID
	}
	var ordinal int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0)+1 FROM turns WHERE conversation=?`, c.ID).Scan(&ordinal); err != nil {
		return api.Acceptance{}, false, err
	}
	t.Status = "queued"
	t.Revision = 1
	t.NextEventSequence = 2
	t.UpdatedAt = time.Now().UTC()
	c.UpdatedAt = t.UpdatedAt
	if personal {
		t.Status = "running"
		t.Revision++
		t.NextEventSequence++
		when := t.UpdatedAt
		m.DeliveredAt = &when
	}
	event := in.InitialEvent
	event.TurnID = t.ID
	event.Sequence = 1
	event.Type = "turn.accepted"
	if len(event.Data) == 0 || string(event.Data) == "null" {
		event.Data = encode(map[string]string{"status": "queued"})
	}
	var acceptedPayload map[string]json.RawMessage
	if json.Unmarshal(event.Data, &acceptedPayload) != nil || acceptedPayload == nil {
		return api.Acceptance{}, false, ErrInvalid
	}
	if t.RetrySourceTurnID == "" {
		var messageOrdinal int64
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0)+2 FROM messages WHERE conversation=?`, c.ID).Scan(&messageOrdinal); err != nil {
			return api.Acceptance{}, false, err
		}
		m.Ordinal = messageOrdinal
		if _, err = tx.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?)`, m.ID, c.ID, encode(m), messageOrdinal); err != nil {
			return api.Acceptance{}, false, err
		}
	}
	acceptedPayload["actionMode"] = encode(c.ActionMode)
	acceptedPayload["message"] = encode(m)
	acceptedPayload["messageId"] = encode(t.MessageID)
	acceptedPayload["revision"] = encode(t.Revision)
	if t.RetrySourceTurnID != "" {
		acceptedPayload["retrySourceTurnId"] = encode(t.RetrySourceTurnID)
	}
	event.Data = encode(acceptedPayload)
	event.OccurredAt = t.UpdatedAt
	if _, err = tx.ExecContext(ctx, `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,?)`, t.ID, c.ID, encode(t), t.Status, ordinal); err != nil {
		return api.Acceptance{}, false, ErrConflict
	}
	event, err = appendEvent(ctx, tx, c.ID, event)
	if err != nil {
		return api.Acceptance{}, false, err
	}
	a := api.Acceptance{Conversation: c, Message: m, Turn: t, Job: in.Job, Events: []api.Event{event}}
	if personal {
		running, appendErr := appendEvent(ctx, tx, c.ID, api.Event{
			TurnID: t.ID, Sequence: 2, Type: "turn.running",
			Data: encode(map[string]any{
				"status":    "running",
				"messageId": t.MessageID,
				"revision":  t.Revision,
				"message":   m,
			}),
			OccurredAt: t.UpdatedAt,
		})
		if appendErr != nil {
			return api.Acceptance{}, false, appendErr
		}
		a.Events = append(a.Events, running)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO requests(workspace,key,digest,conversation,response) VALUES(?,?,?,?,?)`, c.WorkspaceID, key, fingerprint, c.ID, encode(a)); err != nil {
		return api.Acceptance{}, false, err
	}
	if err = commitDispatchAcceptance(ctx, tx, dispatch, t); err != nil {
		return api.Acceptance{}, false, err
	}
	if c.ProjectID != "" && c.ThreadID == "" {
		if err = s.renameThread(ctx, tx, c); err != nil {
			return api.Acceptance{}, false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(c), c.ID); err != nil {
		return api.Acceptance{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return api.Acceptance{}, false, err
	}
	return a, true, nil
}

func (s *Store) acceptCollaborationBatch(ctx context.Context, tx *sql.Tx, c api.Conversation, m *api.Message, t *api.Turn, batchID string) error {
	if err := s.consumeCollaborationBatch(ctx, tx, c, batchID, t.ID, m.Text); err != nil {
		return err
	}
	t.Text = m.Text
	var saved []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM collaboration_batches WHERE id=? AND conversation=?`, batchID, c.ID).Scan(&saved); err != nil {
		return err
	}
	var batch api.CollaborationBatch
	if json.Unmarshal(saved, &batch) != nil {
		return ErrInvalid
	}
	sources, err := s.batchSourceTurns(ctx, tx, c, batch)
	if err != nil {
		return err
	}
	t.CollaborationRootTurnID = collaborationBatchRoot(sources)
	if c.ThreadID != "" {
		if sourceTurn, sourceMessage, ok := collaborationThreadSource(t.ExecutionGeneration, sources); ok {
			t.ThreadSourceTurnID = sourceTurn
			t.ThreadSourceMessageID = sourceMessage
		}
	}
	m.Text = batch.MessageText()
	internal, err := s.projectThreadCoordination(ctx, tx, c, batch)
	if err != nil {
		return err
	}
	if internal {
		m.Action = projectThreadCoordinationAction
	}
	return nil
}

func (s *Store) batchSourceTurns(ctx context.Context, tx *sql.Tx, c api.Conversation, batch api.CollaborationBatch) ([]api.Turn, error) {
	sources := make([]api.Turn, 0, len(batch.Receipts))
	for _, receipt := range batch.Receipts {
		source, err := s.turn(ctx, tx, c.WorkspaceID, c.ID, receipt.SourceTurnID)
		if err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, nil
}

// 合并回执只有属于同一人类根时才能继承委派权。混合根仍可汇总，但不能借它开新根。
func collaborationBatchRoot(sources []api.Turn) string {
	var root string
	for index, source := range sources {
		candidate := source.CollaborationRootTurnID
		if candidate == "" {
			candidate = source.ID
		}
		if index == 0 {
			root = candidate
			continue
		}
		if root != candidate {
			return ""
		}
	}
	return root
}

// 子 Thread 同代次同源协作续轮继承父派发来源，保证后续回执继续返回项目主会话。
func collaborationThreadSource(generation uint64, sources []api.Turn) (string, string, bool) {
	if len(sources) == 0 {
		return "", "", false
	}
	first := sources[0]
	if first.ThreadSourceTurnID == "" || first.ExecutionGeneration != generation {
		return "", "", false
	}
	for _, source := range sources[1:] {
		if source.ExecutionGeneration != generation || source.ThreadSourceTurnID != first.ThreadSourceTurnID || source.ThreadSourceMessageID != first.ThreadSourceMessageID {
			return "", "", false
		}
	}
	return first.ThreadSourceTurnID, first.ThreadSourceMessageID, true
}

func sameRetrySkills(a, b json.RawMessage) bool {
	var left, right []any
	if len(a) > 0 && json.Unmarshal(a, &left) != nil || len(b) > 0 && json.Unmarshal(b, &right) != nil {
		return false
	}
	if len(left) == 0 && len(right) == 0 {
		return true
	}
	return digest(left) == digest(right)
}

func appendEvent(ctx context.Context, tx *sql.Tx, conversation string, e api.Event) (api.Event, error) {
	result, err := tx.ExecContext(ctx, `INSERT INTO events(conversation,turn,sequence,document) VALUES(?,?,?,?)`, conversation, e.TurnID, e.Sequence, encode(e))
	if err != nil {
		return e, err
	}
	cursor, err := result.LastInsertId()
	e.Cursor = uint64(cursor)
	return e, err
}
func (s *Store) Detail(ctx context.Context, ws, id string) (api.Detail, error) {
	questions, err := s.ListQuestions(ctx, ws, id)
	if err != nil {
		return api.Detail{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Detail{}, err
	}
	defer tx.Rollback()
	c, err := s.conversation(ctx, tx, ws, id)
	if err != nil {
		return api.Detail{}, err
	}
	queue, err := readQueueState(ctx, tx, id)
	if err != nil {
		return api.Detail{}, err
	}
	out := api.Detail{Queue: queue, Conversation: c, Messages: []api.Message{}, Turns: []api.Turn{}, Events: []api.Event{}, Proposals: []json.RawMessage{}, Questions: questions}
	if out.Messages, err = readConversationMessages(ctx, tx, id); err != nil {
		return out, err
	}
	for _, item := range []struct {
		query  string
		target any
	}{
		{`SELECT document FROM turns WHERE conversation=? ORDER BY ordinal,id`, &out.Turns},
		{`SELECT document FROM collaboration WHERE conversation=? AND kind='proposal' ORDER BY id`, &out.Proposals},
	} {
		rows, e := tx.QueryContext(ctx, item.query, id)
		if e != nil {
			return out, e
		}
		values := []json.RawMessage{}
		for rows.Next() {
			var b []byte
			if e = rows.Scan(&b); e != nil {
				rows.Close()
				return out, e
			}
			values = append(values, b)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return out, e
		}
		if e = json.Unmarshal(encode(values), item.target); e != nil {
			return out, e
		}
	}
	if err := applyLoadedDetailStatus(ctx, tx, &out); err != nil {
		return out, err
	}
	out.Events, err = readEvents(ctx, tx, id, 0, 0)
	if err != nil {
		return out, err
	}
	if err = projectLegacyMessageContent(&out); err != nil {
		return out, err
	}
	if err = projectLegacyLiveMessages(ctx, tx, &out); err != nil {
		return out, err
	}
	if err = s.projectMessageThreadReferences(ctx, tx, &out); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func readConversationMessages(ctx context.Context, tx *sql.Tx, conversationID string) ([]api.Message, error) {
	rows, err := tx.QueryContext(ctx, `SELECT ordinal,document FROM messages WHERE conversation=? ORDER BY ordinal,id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	messages := []api.Message{}
	for rows.Next() {
		var ordinal int64
		var raw []byte
		if err = rows.Scan(&ordinal, &raw); err != nil {
			return nil, err
		}
		var message api.Message
		if err = json.Unmarshal(raw, &message); err != nil {
			return nil, err
		}
		message.Ordinal = ordinal
		messages = append(messages, message)
	}
	return messages, rows.Err()
}
func readEvents(ctx context.Context, tx *sql.Tx, id string, after uint64, limit int) ([]api.Event, error) {
	paged := limit > 0
	if limit <= 0 {
		limit = 100000
	}
	rows, err := tx.QueryContext(ctx, `SELECT cursor,document FROM events WHERE conversation=? AND cursor>? ORDER BY cursor LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Event{}
	pageBytes := 0
	for rows.Next() {
		var cursor uint64
		var b []byte
		var e api.Event
		if err = rows.Scan(&cursor, &b); err != nil {
			return nil, err
		}
		// limit 是条数上限，不能让大帧批次超过 gRPC 消息预算；下一页仍从最后返回 cursor 续传。
		if paged && len(out) > 0 && pageBytes+len(b) > api.MaxMessageBytes/2 {
			break
		}
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		e.Cursor = cursor
		out = append(out, e)
		pageBytes += len(b)
	}
	return out, rows.Err()
}
func (s *Store) Events(ctx context.Context, ws, id string, after uint64, limit int) ([]api.Event, error) {
	if limit < 1 || limit > 1000 {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = s.conversation(ctx, tx, ws, id); err != nil {
		return nil, err
	}
	return readEvents(ctx, tx, id, after, limit)
}
func (s *Store) Rename(ctx context.Context, ws, id, title string) (api.Conversation, error) {
	title = strings.TrimSpace(title)
	if title == "" || len([]rune(title)) > 160 {
		return api.Conversation{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Conversation{}, err
	}
	defer tx.Rollback()
	c, err := s.conversation(ctx, tx, ws, id)
	if err != nil {
		return c, err
	}
	c.Title = title
	c.UpdatedAt = time.Now().UTC()
	if err = s.renameThread(ctx, tx, c); err != nil {
		return c, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(c), id)
	if err != nil {
		return c, err
	}
	return c, tx.Commit()
}
func (s *Store) deleteConversation(ctx context.Context, ws, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	conversation, err := s.conversation(ctx, tx, ws, id)
	if err != nil {
		return err
	}
	if err = s.conversationDeletionAllowed(ctx, tx, conversation); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET status='canceled',document=json_set(document,'$.status','canceled') WHERE conversation=? AND status IN ('queued','running')`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE permission_requests SET state='canceled',document=json_set(document,'$.state','canceled') WHERE conversation=? AND state='pending'`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET state='canceled',document=json_set(document,'$.state','canceled') WHERE conversation=? AND state='pending'`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET deleted=1 WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) conversationDeletionAllowed(ctx context.Context, tx *sql.Tx, conversation api.Conversation) error {
	ws, id := conversation.WorkspaceID, conversation.ID
	if conversation.ProjectID != "" {
		project, e := s.project(ctx, tx, ws, conversation.ProjectID, true)
		if e != nil {
			return e
		}
		if isProjectKind(project.Kind) && project.MainConversationID == id {
			return ErrConflict
		}
	}
	if err := threadDeletionAllowed(ctx, tx, id); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM turns t
		WHERE t.conversation=? AND t.status='running'
			AND NOT EXISTS (SELECT 1 FROM permission_requests p WHERE p.conversation=t.conversation AND p.turn=t.id AND p.state='pending')
			AND NOT EXISTS (SELECT 1 FROM user_questions q WHERE q.conversation=t.conversation AND q.turn=t.id AND q.state='pending')`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrActive
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM turns t
		WHERE t.conversation=? AND t.status='queued'
			AND NOT EXISTS (SELECT 1 FROM queue_controls qc WHERE qc.conversation=t.conversation AND qc.paused=1)`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrActive
	}
	return nil
}

// ExportJournal is a recoverable projection, not a second independently written
// event authority. SQLite commits the event and message/status atomically. A
// crash during export leaves the previous valid journal; reopening can rebuild.
func (s *Store) ExportJournal(ctx context.Context) error {
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	if err := s.cleanupJournalProjections(); err != nil {
		return err
	}
	file, err := os.CreateTemp(s.root, ".events-*.ndjson")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	rows, err := s.db.QueryContext(ctx, `SELECT cursor,conversation,document FROM events ORDER BY cursor`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cursor uint64
		var conv string
		var b json.RawMessage
		if err = rows.Scan(&cursor, &conv, &b); err != nil {
			rows.Close()
			return err
		}
		if err = json.NewEncoder(file).Encode(struct {
			Cursor       uint64          `json:"cursor"`
			Conversation string          `json:"conversationId"`
			Event        json.RawMessage `json:"event"`
		}{cursor, conv, b}); err != nil {
			rows.Close()
			return err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = os.Rename(file.Name(), filepath.Join(s.root, "events.ndjson")); err != nil {
		return err
	}
	dir, err := os.Open(s.root)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (s *Store) String() string { return fmt.Sprintf("AgentConversationStore(owner=%s)", s.owner) }

func (s *Store) Locate(ctx context.Context, id string) (api.Conversation, error) {
	var ws string
	err := s.db.QueryRowContext(ctx, `SELECT workspace FROM conversations WHERE id=? AND deleted=0`, id).Scan(&ws)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Conversation{}, ErrNotFound
	}
	if err != nil {
		return api.Conversation{}, err
	}
	return s.Binding(ctx, ws, id)
}

// TurnActionMode 只读取指定轮次受理时的授权模式；旧事件无字段时返回空值。
func (s *Store) TurnActionMode(ctx context.Context, workspace, conversation, turn string) (string, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT event.document FROM events event
		JOIN conversations c ON c.id=event.conversation JOIN turns t ON t.conversation=c.id
		WHERE c.workspace=? AND c.id=? AND t.id=?
		AND json_extract(event.document,'$.turnId')=t.id AND json_extract(event.document,'$.type')='turn.accepted'`, workspace, conversation, turn).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	var event api.Event
	if err = json.Unmarshal(raw, &event); err != nil {
		return "", err
	}
	var payload struct {
		ActionMode string `json:"actionMode"`
	}
	err = json.Unmarshal(event.Data, &payload)
	return payload.ActionMode, err
}

func (s *Store) ActionMode(ctx context.Context, ws, id, mode string, revision uint64) (api.Conversation, error) {
	if mode != "automatic" && mode != "smart_approval" && mode != "confirm_each" {
		return api.Conversation{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Conversation{}, err
	}
	defer tx.Rollback()
	c, err := s.conversation(ctx, tx, ws, id)
	if err != nil {
		return c, err
	}
	if c.ActionModeRevision != revision {
		return c, ErrConflict
	}
	c.ActionMode = mode
	c.ActionModeRevision++
	c.UpdatedAt = time.Now().UTC()
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(c), id); err != nil {
		return c, err
	}
	return c, tx.Commit()
}

func registeredRuntime(id string) bool {
	_, ok := agentruntime.LookupChatRuntime(id)
	return ok && strings.TrimSpace(id) == id
}
