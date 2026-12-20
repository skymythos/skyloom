package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (r fakeRow) Scan(dest ...any) error { return r.scanFn(dest...) }

type fakeRows struct {
	items [][]any
	idx   int
	err   error
}

func (r *fakeRows) Close()                                       {}
func (r *fakeRows) Err() error                                   { return r.err }
func (r *fakeRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *fakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *fakeRows) Next() bool {
	if r.idx >= len(r.items) {
		return false
	}
	r.idx++
	return true
}
func (r *fakeRows) Scan(dest ...any) error {
	row := r.items[r.idx-1]
	for i := range dest {
		switch d := dest[i].(type) {
		case *[]byte:
			*d = row[i].([]byte)
		case *json.RawMessage:
			*d = json.RawMessage(row[i].([]byte))
		case *string:
			*d = row[i].(string)
		case *int64:
			*d = row[i].(int64)
		case *time.Time:
			*d = row[i].(time.Time)
		}
	}
	return nil
}
func (r *fakeRows) Values() ([]any, error) { return nil, nil }
func (r *fakeRows) RawValues() [][]byte    { return nil }
func (r *fakeRows) Conn() *pgx.Conn        { return nil }

type scriptedQuerier struct {
	execFn     func(sql string, args ...any) (pgconn.CommandTag, error)
	queryFn    func(sql string, args ...any) (pgx.Rows, error)
	queryRowFn func(sql string, args ...any) pgx.Row
}

func (q *scriptedQuerier) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if q.execFn != nil {
		return q.execFn(sql, args...)
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (q *scriptedQuerier) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	if q.queryFn != nil {
		return q.queryFn(sql, args...)
	}
	return &fakeRows{}, nil
}

func (q *scriptedQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if q.queryRowFn != nil {
		return q.queryRowFn(sql, args...)
	}
	return fakeRow{scanFn: func(dest ...any) error { return pgx.ErrNoRows }}
}

func TestPostgresStoreAgentsCRUD(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	agent := ManagedAgent{ID: "ma-1", WorkspaceID: "ws-1", Slug: "bot", Name: "Bot", CreatedAt: now, UpdatedAt: now}
	raw, _ := json.Marshal(agent)

	q := &scriptedQuerier{
		queryFn: func(_ string, _ ...any) (pgx.Rows, error) {
			return &fakeRows{items: [][]any{{raw}}}, nil
		},
		queryRowFn: func(_ string, _ ...any) pgx.Row {
			return fakeRow{scanFn: func(dest ...any) error { *dest[0].(*[]byte) = raw; return nil }}
		},
	}
	store := PostgresStore{query: q}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate err=%v", err)
	}
	if list, err := store.ListAgents(t.Context(), "ws-1"); err != nil || len(list) != 1 {
		t.Fatalf("ListAgents = %d, err=%v", len(list), err)
	}
	if got, err := store.GetAgentBySlug(t.Context(), "ws-1", "bot"); err != nil || got.ID != "ma-1" {
		t.Fatalf("GetAgentBySlug = %+v, err=%v", got, err)
	}
	if saved, err := store.SaveAgent(t.Context(), agent, 0); err != nil || saved.Revision != 1 {
		t.Fatalf("SaveAgent insert = %+v, err=%v", saved, err)
	}
	q.execFn = func(_ string, _ ...any) (pgconn.CommandTag, error) {
		return pgconn.CommandTag{}, &pgconn.PgError{Code: "23505"}
	}
	if _, err := store.SaveAgent(t.Context(), agent, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on 23505, got %v", err)
	}
	q.execFn = func(_ string, _ ...any) (pgconn.CommandTag, error) {
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}
	if err := store.deleteAgentLocked(t.Context(), "ws-1", "ma-1", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on zero delete rows, got %v", err)
	}
}

func TestPostgresStoreVersionsSessionsAndEvents(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 30, 0, 0, time.UTC)
	agent := ManagedAgent{ID: "ma-1", WorkspaceID: "ws-1", Slug: "bot", Name: "Bot"}
	agentRaw, _ := json.Marshal(agent)
	ver := ManagedAgentVersion{WorkspaceID: "ws-1", AgentID: "ma-1", Version: 2, Digest: "d", Snapshot: agent, PublishedAt: now}
	verRaw, _ := json.Marshal(ver)
	sess := Session{ID: "sess-1", WorkspaceID: "ws-1", AgentID: "ma-1", AgentSlug: "bot", AgentVersion: 2, ManagedRunID: "mr-1", CreatedAt: now, UpdatedAt: now}
	sessRaw, _ := json.Marshal(sess)

	q := &scriptedQuerier{
		queryRowFn: func(sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "MAX(version)"):
				return fakeRow{scanFn: func(dest ...any) error { *dest[0].(*int) = 1; return nil }}
			case strings.Contains(sql, "autopilot_managed_agents"):
				return fakeRow{scanFn: func(dest ...any) error { *dest[0].(*[]byte) = agentRaw; return nil }}
			case strings.Contains(sql, "autopilot_managed_agent_versions"):
				return fakeRow{scanFn: func(dest ...any) error { *dest[0].(*[]byte) = verRaw; return nil }}
			case strings.Contains(sql, "INSERT INTO autopilot_session_events"):
				return fakeRow{scanFn: func(dest ...any) error { *dest[0].(*int64) = 3; return nil }}
			default:
				return fakeRow{scanFn: func(dest ...any) error { *dest[0].(*[]byte) = sessRaw; return nil }}
			}
		},
		queryFn: func(sql string, _ ...any) (pgx.Rows, error) {
			if strings.Contains(sql, "autopilot_session_events") {
				return &fakeRows{items: [][]any{{"evt-1", "sess-1", int64(3), "user.message", "u-1", []byte(`{"text":"hi"}`), now}}}, nil
			}
			if strings.Contains(sql, "autopilot_sessions") {
				return &fakeRows{items: [][]any{{sessRaw}}}, nil
			}
			return &fakeRows{items: [][]any{{verRaw}}}, nil
		},
	}
	store := PostgresStore{query: q}
	published, err := store.publishVersionLocked(t.Context(), ver)
	if err != nil || published.Version != 2 {
		t.Fatalf("PublishVersion = %+v, err=%v", published, err)
	}
	if got, err := store.LatestVersion(t.Context(), "ws-1", "ma-1"); err != nil || got.Version != 2 {
		t.Fatalf("LatestVersion = %+v, err=%v", got, err)
	}
	if _, err := store.CreateSession(t.Context(), sess); err != nil {
		t.Fatalf("CreateSession err=%v", err)
	}
	if list, err := store.ListSessions(t.Context(), "ws-1", "ma-1"); err != nil || len(list) != 1 {
		t.Fatalf("ListSessions = %d, err=%v", len(list), err)
	}
	evt, err := store.AppendEvent(t.Context(), "ws-1", SessionEvent{ID: "evt-1", SessionID: "sess-1", Kind: "user.message"})
	if err != nil || evt.Seq != 3 {
		t.Fatalf("AppendEvent = %+v, err=%v", evt, err)
	}
	if got, err := store.GetVersion(t.Context(), "ws-1", "ma-1", 2); err != nil || got.Version != 2 {
		t.Fatalf("GetVersion = %+v, err=%v", got, err)
	}
	if vers, err := store.ListVersions(t.Context(), "ws-1", "ma-1"); err != nil || len(vers) != 1 {
		t.Fatalf("ListVersions = %d, err=%v", len(vers), err)
	}
	if _, err := store.GetSession(t.Context(), "ws-1", "sess-1"); err != nil {
		t.Fatalf("GetSession err=%v", err)
	}
	if events, err := store.ListEvents(t.Context(), "ws-1", "sess-1"); err != nil || len(events) != 1 || events[0].Seq != 3 {
		t.Fatalf("ListEvents = %+v, err=%v", events, err)
	}
	q.execFn = func(_ string, _ ...any) (pgconn.CommandTag, error) {
		return pgconn.NewCommandTag("INSERT 0"), nil
	}
	if _, err := store.CreateSession(t.Context(), sess); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate session, got %v", err)
	}
	_ = NewPostgresStore(nil)
}
