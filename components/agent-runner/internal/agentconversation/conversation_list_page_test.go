package agentconversation

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func insertDirectoryConversation(t *testing.T, s *Store, id, workspace, updated string) {
	t.Helper()
	stamp, err := time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		t.Fatal(err)
	}
	c := api.Conversation{ID: id, UserID: "owner", WorkspaceID: workspace, Type: "agent_session", Title: id, UpdatedAt: stamp}
	if _, err = s.db.ExecContext(t.Context(), `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, id, workspace, encode(c)); err != nil {
		t.Fatal(err)
	}
}

func directoryIDs(page api.ConversationListPage) []string {
	ids := []string{}
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestConversationListPageSortsActualInstantsWithNanosecondPrecision(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	for _, row := range []struct{ id, updated string }{
		{"tie-z", "2026-11-15T00:00:00.123456789Z"},
		{"plain", "2026-11-15T00:00:00Z"},
		{"nano-one", "2026-11-15T00:00:00.000000001Z"},
		{"tie-a", "2026-11-15T01:00:00.123456789+01:00"},
		{"nano-two", "2026-11-15T00:00:00.000000002Z"},
		{"older", "2026-11-14T23:59:59.999999999Z"},
		{"future", "9999-12-31T23:59:59.999999999-01:00"},
		{"ancient", "0000-01-01T00:00:00.000000001+01:00"},
	} {
		insertDirectoryConversation(t, s, row.id, "workspace", row.updated)
	}
	page, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 100})
	want := []string{"future", "tie-a", "tie-z", "nano-two", "nano-one", "plain", "older", "ancient"}
	if err != nil || page.Total != len(want) || !reflect.DeepEqual(directoryIDs(page), want) {
		t.Fatalf("instant order=%v total=%d err=%v", directoryIDs(page), page.Total, err)
	}
	if !page.Items[1].UpdatedAt.Equal(page.Items[2].UpdatedAt) || page.Items[3].UpdatedAt.Nanosecond() != 2 {
		t.Fatal("sorting changed timestamp precision or timezone instant")
	}
}

func TestConversationListPageFiltersBeforeOffsetAndCountsOnlySelectedTurns(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	for _, id := range []string{"a", "b", "c", "deleted"} {
		insertDirectoryConversation(t, s, id, "workspace", "2026-11-15T00:00:00Z")
	}
	insertDirectoryConversation(t, s, "other", "foreign", "2026-11-16T00:00:00Z")
	if _, err := s.db.Exec(`UPDATE conversations SET deleted=1 WHERE id='deleted'`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ id, state string }{{"run-1", "running"}, {"run-2", "running"}, {"done", "succeeded"}} {
		if _, err := s.db.Exec(`INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,'c','{}',?,1)`, row.id, row.state); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 1, Offset: 1, ExcludedIDs: []string{"a"}})
	if err != nil || page.Total != 2 || !reflect.DeepEqual(directoryIDs(page), []string{"c"}) || page.Items[0].RunningTurnCount != 2 {
		t.Fatalf("filtered page=%+v err=%v", page, err)
	}
	for _, excluded := range [][]string{nil, {}} {
		page, err = s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 2, ExcludedIDs: excluded})
		if err != nil || page.Total != 3 || !reflect.DeepEqual(directoryIDs(page), []string{"a", "b"}) {
			t.Fatalf("empty excluded=%v page=%+v err=%v", excluded, page, err)
		}
	}
	legacy, err := s.List(t.Context(), "workspace")
	if err != nil || len(legacy) != 3 {
		t.Fatalf("legacy list changed: %d %v", len(legacy), err)
	}
}

func TestConversationListPageEmptyOffsetsAndInvalidQueries(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	insertDirectoryConversation(t, s, "a", "workspace", "2026-11-15T00:00:00Z")
	for _, offset := range []int{1, 100, math.MaxInt - 1} {
		page, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 1, Offset: offset})
		if err != nil || page.Total != 1 || page.Items == nil || len(page.Items) != 0 {
			t.Fatalf("empty offset %d: %+v %v", offset, page, err)
		}
	}
	page, err := s.ListPage(t.Context(), "empty", api.ConversationListQuery{Limit: 100})
	if err != nil || page.Total != 0 || page.Items == nil || len(page.Items) != 0 {
		t.Fatalf("empty scope=%+v %v", page, err)
	}
	for _, query := range []api.ConversationListQuery{{}, {Limit: -1}, {Limit: 101}, {Limit: 1, Offset: -1}, {Limit: 1, Offset: math.MaxInt}} {
		if _, err = s.ListPage(t.Context(), "workspace", query); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid query %+v accepted: %v", query, err)
		}
	}
	if _, err = s.ListPage(t.Context(), "bad/workspace", api.ConversationListQuery{Limit: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid scope accepted: %v", err)
	}
}

func TestConversationListPageRejectsVisibleCorruptionWithoutSchemaFailure(t *testing.T) {
	t.Parallel()
	for _, document := range []string{`{"id":`, `{"updatedAt":"not-a-time"}`} {
		t.Run(document, func(t *testing.T) {
			s := openTest(t)
			insertDirectoryConversation(t, s, "a", "workspace", "2026-11-15T00:00:00Z")
			// 模拟升级前已损坏的行；不削弱生产的 purge / state 触发器。
			_, err := s.db.Exec(`DROP TRIGGER purge_guard_conversations_INSERT; DROP TRIGGER purge_guard_conversations_UPDATE; DROP TRIGGER local_state_conversations_UPDATE`)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec(`INSERT INTO conversations(id,workspace,document) VALUES('z-bad','workspace',?)`, document); err != nil {
				t.Fatalf("new expression index rejected legacy corruption fixture: %v", err)
			}
			if _, err = s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 1}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("visible corruption outside selected page silently omitted: %v", err)
			}
			page, err := s.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 1, ExcludedIDs: []string{"z-bad"}})
			if err != nil || page.Total != 1 || len(page.Items) != 1 {
				t.Fatalf("excluded corruption affected visible scope: %+v %v", page, err)
			}
			root := s.root
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(root, "owner")
			if err != nil {
				t.Fatalf("old database with bad document failed to open: %v", err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			if _, err = reopened.ListPage(t.Context(), "workspace", api.ConversationListQuery{Limit: 1}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("reopen hid corruption: %v", err)
			}
		})
	}
}

func TestConversationListPageRPCScopesOwnerGenerationAndQuery(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	insertDirectoryConversation(t, s, "local", "workspace", "2026-11-15T00:00:00Z")
	insertDirectoryConversation(t, s, "foreign", "foreign", "2026-11-15T00:00:00Z")
	server, err := NewServer(t.Context(), s, 7, localRunner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	request := &api.Request{Operation: api.OperationConversationListPage, WorkspaceID: "workspace", Value: encode(api.ConversationListQuery{Limit: 1})}
	reply, err := server.Call(ctx, request)
	if err != nil || reply.Error != "" {
		t.Fatalf("page RPC failed: %+v %v", reply, err)
	}
	var page api.ConversationListPage
	if err = json.Unmarshal(reply.Data, &page); err != nil || page.Total != 1 || !reflect.DeepEqual(directoryIDs(page), []string{"local"}) {
		t.Fatalf("RPC returned foreign workspace: %+v %v", page, err)
	}
	for _, identity := range []struct{ owner, generation string }{{"foreign-owner", "7"}, {"owner", "6"}} {
		denied := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", identity.owner, "x-fusion-runtime-generation", identity.generation))
		if _, err = server.Call(denied, request); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("foreign owner/generation accepted: %v", err)
		}
	}
	for _, raw := range []string{`{`, `null`, `{"limit":101}`, `{"limit":1,"offset":-1}`} {
		request.Value = json.RawMessage(raw)
		if reply, err = server.Call(ctx, request); err != nil || reply.Error != "invalid" {
			t.Fatalf("invalid RPC query %q: %+v %v", raw, reply, err)
		}
	}
}
