package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// initProjectClones 保留独立项目队列；项目尚未绑定主会话时也可持久化克隆。
func (s *Store) initProjectClones(ctx context.Context) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS project_repository_clones(id TEXT PRIMARY KEY,project TEXT NOT NULL REFERENCES projects(id),revision INTEGER NOT NULL,document BLOB NOT NULL)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS project_clone_request ON project_repository_clones(project,json_extract(document,'$.RequestID'))`,
		`CREATE TABLE IF NOT EXISTS legacy_project_repository_clones(id TEXT PRIMARY KEY,project TEXT NOT NULL,workspace TEXT NOT NULL,revision INTEGER NOT NULL,document BLOB NOT NULL)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS legacy_project_clone_request ON legacy_project_repository_clones(project,json_extract(document,'$.RequestID'))`,
		`CREATE VIEW IF NOT EXISTS repository_clone_queue AS SELECT m.id,m.revision,m.document,c.workspace,m.conversation,'' AS project FROM collaboration m JOIN conversations c ON c.id=m.conversation WHERE m.kind='clone' UNION ALL SELECT m.id,m.revision,m.document,p.workspace,'' AS conversation,m.project FROM project_repository_clones m JOIN projects p ON p.id=m.project UNION ALL SELECT id,revision,document,workspace,'' AS conversation,project FROM legacy_project_repository_clones`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

type cloneInput struct {
	ID                                                        string          `json:"id"`
	Path                                                      string          `json:"path"`
	CreatedAt                                                 json.RawMessage `json:"createdAt"`
	UpdatedAt                                                 json.RawMessage `json:"updatedAt"`
	UserID, WorkspaceID, ConversationID, ProjectID, MachineID string
	RequestID, RequestSHA256, DestinationKey                  string
	URL, Branch, Directory, ConnectorID, BudgetTotal          string
}

func (d cloneInput) matchesScope(owner string, q api.Request) bool {
	return d.UserID == owner && d.WorkspaceID == q.WorkspaceID && d.ConversationID == q.ConversationID && d.ProjectID == q.ProjectID
}

func (d cloneInput) validIdentity() bool {
	return validID(d.ID) && d.RequestID != "" && len(d.RequestID) <= 128 && !strings.ContainsAny(d.RequestID, "\x00\r\n") && d.RequestSHA256 != ""
}

func (s *Store) cloneInput(q api.Request) (cloneInput, map[string]json.RawMessage, error) {
	var d cloneInput
	if json.Unmarshal(q.Value, &d) != nil || !d.matchesScope(s.owner, q) || !d.validIdentity() {
		return d, nil, ErrInvalid
	}
	if d.URL != "" && !safeCloneURL(d.URL) {
		return d, nil, ErrInvalid
	}
	// 只持久化安全请求合同；不接收额外 token、stderr 或调用方伪造的租约。
	var fields map[string]json.RawMessage
	if json.Unmarshal(encode(d), &fields) != nil {
		return d, nil, ErrInvalid
	}
	_, err := cloneLeaseExpiry(fields)
	return d, fields, err
}

func cloneRemote(value string) (*url.URL, error) {
	if !strings.Contains(value, "://") {
		host, path, ok := strings.Cut(value, ":")
		if !ok || path == "" {
			return nil, ErrInvalid
		}
		value = "ssh://" + host + "/" + path
	}
	return url.Parse(value)
}

func safeCloneURL(value string) bool {
	u, err := cloneRemote(value)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" || u.ForceQuery {
		return false
	}
	if u.Scheme == "ssh" {
		_, password := u.User.Password()
		return !password
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.User == nil
}

func cloneReadOnlyScope(operation string) bool {
	return operation == "clone.list" || operation == "clone.complete"
}

func validateCloneReconcileScope(q api.Request) error {
	if !validID(q.WorkspaceID) || q.ConversationID != "" || q.ProjectID != "" {
		return ErrInvalid
	}
	return nil
}

func (s *Store) validateCloneScope(ctx context.Context, tx *sql.Tx, q api.Request) error {
	if q.Operation == "clone.reconcile" {
		return validateCloneReconcileScope(q)
	}
	if q.ProjectID != "" {
		if q.ConversationID != "" {
			return ErrInvalid
		}
		_, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, cloneReadOnlyScope(q.Operation) || q.Operation == "clone.claim")
		return err
	}
	c, err := s.conversation(ctx, tx, q.WorkspaceID, q.ConversationID)
	if err == nil && c.ProjectID != "" && !cloneReadOnlyScope(q.Operation) {
		_, err = s.project(ctx, tx, q.WorkspaceID, c.ProjectID, false)
	}
	return err
}

func (s *Store) writeClone(ctx context.Context, tx *sql.Tx, fields map[string]json.RawMessage, revision *uint64) error {
	var d struct {
		ID, ProjectID string
		Revision      uint64
		Legacy        bool
	}
	if json.Unmarshal(encode(fields), &d) != nil {
		return ErrInvalid
	}
	if d.Legacy {
		return writeLegacyClone(ctx, tx, fields, revision)
	}
	if d.ProjectID == "" {
		return s.writeMember(ctx, tx, "clone", encode(fields), revision)
	}
	if revision == nil {
		_, err := tx.ExecContext(ctx, `INSERT INTO project_repository_clones(id,project,revision,document) VALUES(?,?,?,?)`, d.ID, d.ProjectID, d.Revision, encode(fields))
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE project_repository_clones SET document=?,revision=? WHERE id=? AND project=? AND revision=?`, encode(fields), d.Revision, d.ID, d.ProjectID, *revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}

func safeCloneErrorCode(code string) bool {
	switch code {
	case "", "chat.repository_clone_interrupted", "chat.repository_clone_timeout", "chat.repository_clone_authentication", "chat.repository_clone_existing", "chat.repository_clone_host_key", "chat.repository_clone_network", "chat.repository_clone_runtime_upgrade_required", "chat.repository_clone_invalid", "chat.repository_clone_failed", "chat.session_files_forbidden", "chat.session_files_not_found", "chat.session_files_not_supported", "chat.session_files_unavailable":
		return true
	default:
		return false
	}
}

func settleArchivedProjectClones(ctx context.Context, tx *sql.Tx) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, statement := range []string{
		`UPDATE project_repository_clones SET revision=revision+1,document=json_set(document,'$.state','interrupted','$.errorCode','chat.repository_clone_interrupted','$.updatedAt',?,'$.revision',revision+1) WHERE project IN (SELECT id FROM projects WHERE archived=1) AND json_extract(document,'$.state')='queued' AND NOT EXISTS(SELECT 1 FROM project_purges p WHERE p.project=project_repository_clones.project)`,
		`UPDATE legacy_project_repository_clones SET revision=revision+1,document=json_set(document,'$.state','interrupted','$.errorCode','chat.repository_clone_interrupted','$.updatedAt',?,'$.revision',revision+1) WHERE project IN (SELECT id FROM projects WHERE archived=1) AND json_extract(document,'$.state')='queued' AND NOT EXISTS(SELECT 1 FROM project_purges p WHERE p.project=legacy_project_repository_clones.project)`,
	} {
		if _, err := tx.ExecContext(ctx, statement, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) claimCloneScope(ctx context.Context, tx *sql.Tx, q api.Request) (any, error) {
	if q.ProjectID != "" {
		p, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, true)
		if err != nil {
			return nil, err
		}
		if p.Archived {
			return map[string]any{"fresh": false}, tx.Commit()
		}
	}
	return s.claimQueuedClone(ctx, tx, q.WorkspaceID)
}

func (s *Store) validateQueuedClone(ctx context.Context, tx *sql.Tx, workspace string, body []byte) error {
	var d cloneInput
	if json.Unmarshal(body, &d) != nil || d.UserID != s.owner || d.WorkspaceID != workspace {
		return ErrForbidden
	}
	return s.validateCloneScope(ctx, tx, api.Request{Operation: "clone.claim", WorkspaceID: workspace, ProjectID: d.ProjectID, ConversationID: d.ConversationID})
}

func readClone(ctx context.Context, tx *sql.Tx, q api.Request) ([]byte, error) {
	var body []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM repository_clone_queue WHERE id=? AND workspace=? AND conversation=? AND project=?`, q.TurnID, q.WorkspaceID, q.ConversationID, q.ProjectID).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return body, err
}

func listClones(ctx context.Context, tx *sql.Tx, q api.Request) (result any, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM repository_clone_queue WHERE workspace=? AND conversation=? AND project=? ORDER BY (project<>'' AND json_extract(document,'$.state') IN ('queued','running')) DESC,json_extract(document,'$.createdAt') DESC,id DESC LIMIT 100`, q.WorkspaceID, q.ConversationID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out := []json.RawMessage{}
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
