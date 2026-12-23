package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestConversationDirectoryPostgresFullTotalIsolationAndStablePages(t *testing.T) {
	r, pool, workspace, owner := newPostgresFixture(t, "directory-pages")
	otherOwner := "00000000-0000-4000-8000-000000000099"
	otherWorkspace := workspace + "-other"
	if _, err := pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,'directory-other@example.test','Other','active','test',now(),now())`, otherOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) SELECT $1,$1,false,now(),now(),organization_id FROM workspaces WHERE id=$2`, otherWorkspace, workspace); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 15, 1, 0, 0, 0, time.UTC)
	insert := func(id, user, ws string, kind workspaceagent.ConversationType, updated time.Time, deleted bool) {
		t.Helper()
		_, err := pool.Exec(t.Context(), `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,created_at,updated_at,deleted_at) VALUES($1,$2,$3,$4,$1,'automatic',1,$5,$5,CASE WHEN $6 THEN $5::timestamptz ELSE NULL END)`, id, user, ws, kind, updated, deleted)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range 125 {
		insert(fmt.Sprintf("c%03d", i), owner, workspace, workspaceagent.ConversationTypeAssistantChat, at, false)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE workspace_chat_conversations SET updated_at=$1 WHERE id='c124'`, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		insert(fmt.Sprintf("native%03d", i), owner, workspace, workspaceagent.ConversationTypeAgentSession, at, false)
	}
	insert("wrong-owner", otherOwner, workspace, workspaceagent.ConversationTypeAssistantChat, at.Add(time.Hour), false)
	insert("wrong-workspace", owner, otherWorkspace, workspaceagent.ConversationTypeAssistantChat, at.Add(time.Hour), false)
	insert("deleted", owner, workspace, workspaceagent.ConversationTypeAssistantChat, at.Add(time.Hour), true)

	full, err := r.ListConversations(t.Context(), owner, workspace, workspaceagent.ConversationTypeAssistantChat)
	if err != nil || len(full) != 125 {
		t.Fatalf("legacy complete reader truncated: count=%d err=%v", len(full), err)
	}
	var got []string
	for offset := 0; offset <= 140; offset += 20 {
		page, err := r.ListConversationPage(t.Context(), owner, workspace, workspaceagent.ConversationTypeAssistantChat, api.ConversationListQuery{Offset: offset, Limit: 20, ExcludedIDs: []string{"c124", "c000"}})
		if err != nil || page.Total != 123 || page.Items == nil || len(page.Items) > 20 {
			t.Fatalf("offset=%d total/page: %+v err=%v", offset, page, err)
		}
		for _, item := range page.Items {
			got = append(got, item.ID)
		}
		if offset >= 123 && len(page.Items) != 0 {
			t.Fatalf("past-end page not empty: %+v", page)
		}
	}
	want := make([]string, 0, 123)
	for i := 1; i < 124; i++ {
		want = append(want, fmt.Sprintf("c%03d", i))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("tie/exclusion/offset changed: got=%v want=%v", got, want)
	}
	for _, scenario := range []struct {
		kind  workspaceagent.ConversationType
		total int
		first string
	}{
		{workspaceagent.ConversationTypeAssistantChat, 125, "c124"}, {workspaceagent.ConversationTypeAgentSession, 3, "native000"}, {"", 128, "c124"},
	} {
		page, err := r.ListConversationPage(t.Context(), owner, workspace, scenario.kind, api.ConversationListQuery{Limit: 1})
		if err != nil || page.Total != scenario.total || len(page.Items) != 1 || page.Items[0].ID != scenario.first {
			t.Fatalf("kind=%s page=%+v err=%v", scenario.kind, page, err)
		}
	}
	for _, scope := range []struct{ owner, workspace string }{{otherOwner, workspace}, {owner, otherWorkspace}} {
		page, err := r.ListConversationPage(t.Context(), scope.owner, scope.workspace, workspaceagent.ConversationTypeAssistantChat, api.ConversationListQuery{Limit: 10})
		if err != nil || page.Total != 1 || len(page.Items) != 1 {
			t.Fatalf("scope crossed: %+v page=%+v err=%v", scope, page, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.ListConversationPage(ctx, owner, workspace, "", api.ConversationListQuery{Limit: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation swallowed: %v", err)
	}

	// Both first-page sources receive the same exclusions before taking their head.
	nativeRows := []workspaceagent.Conversation{{ID: "group-native", UpdatedAt: at.Add(time.Hour)}, {ID: "live-native", UpdatedAt: at.Add(2 * time.Second)}}
	imCalls := 0
	local := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: r,
		GroupExecutions: func(context.Context, string, string) (map[string]struct{}, error) {
			return map[string]struct{}{"group-native": {}, "c124": {}}, nil
		},
		IMOrigins: func(context.Context, string, string) (map[string]struct{}, error) {
			imCalls++
			return map[string]struct{}{"live-native": {}, "c123": {}}, nil
		},
		Transport: localTransportFunc(func(_ context.Context, _ string, q api.Request) (api.Response, error) {
			if q.Operation == "list" {
				data, err := json.Marshal(nativeRows)
				if err != nil {
					t.Fatal(err)
				}
				return api.Response{Data: data}, nil
			}
			var query api.ConversationListQuery
			if err := json.Unmarshal(q.Value, &query); err != nil {
				t.Fatal(err)
			}
			if q.Operation != api.OperationConversationListPage || !slices.Contains(query.ExcludedIDs, "group-native") || !slices.Contains(query.ExcludedIDs, "c124") {
				t.Fatalf("mixed native query=%+v op=%s", query, q.Operation)
			}
			data, err := json.Marshal(workspaceagent.SliceConversationPage(workspaceagent.ExcludeConversationIDs(nativeRows, query.ExcludedIDs), query))
			if err != nil {
				t.Fatal(err)
			}
			return api.Response{Data: data}, nil
		}),
	})
	page, err := local.ListPersonalConversationPage(t.Context(), owner, workspace, "", api.ConversationListQuery{Limit: 2})
	if err != nil || page.Total != 125 || len(page.Items) != 2 || page.Items[0].ID != "live-native" || page.Items[1].ID != "c000" || page.Items[0].OriginChannel != "im" {
		t.Fatalf("mixed heads filtered/paged incorrectly: %+v %v", page, err)
	}
	page, err = local.ListPersonalConversationPage(t.Context(), owner, workspace, workspaceagent.ConversationTypeAssistantChat, api.ConversationListQuery{Offset: 100, Limit: 20})
	if err != nil || page.Total != 124 || len(page.Items) != 20 || page.Items[0].ID != "c100" {
		t.Fatalf("hosted directory did not push exclusion before paging: %+v %v", page, err)
	}
	imCalls = 0
	page, err = local.ListPersonalConversationPage(t.Context(), owner, workspace, "", api.ConversationListQuery{Offset: 2, Limit: 2})
	if err != nil || page.Total != 125 || len(page.Items) != 2 || page.Items[0].ID != "c001" || page.Items[1].ID != "c002" {
		t.Fatalf("mixed deep compatibility lost exclusions/tie order/total: %+v %v", page, err)
	}
	if imCalls != 1 {
		t.Fatalf("mixed deep page queried IM origins %d times, want 1", imCalls)
	}
}

func TestConversationDirectoryPostgresRejectsInvalidBoundsBeforeSQL(t *testing.T) {
	original, _, workspace, owner := newPostgresFixture(t, "directory-bounds")
	r, trace := tracedOnlineHistoryRepository(t, original)
	for _, scenario := range []struct {
		name  string
		kind  workspaceagent.ConversationType
		query api.ConversationListQuery
	}{
		{"unknown kind", "unknown", api.ConversationListQuery{Limit: 1}},
		{"negative offset", "", api.ConversationListQuery{Offset: -1, Limit: 1}},
		{"missing limit", "", api.ConversationListQuery{}},
		{"oversized limit", "", api.ConversationListQuery{Limit: 101}},
		{"offset overflow", "", api.ConversationListQuery{Offset: int(^uint(0) >> 1), Limit: 1}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if _, err := r.ListConversationPage(t.Context(), owner, workspace, scenario.kind, scenario.query); !errors.Is(err, workspaceagent.ErrInvalid) || trace.queries.Load() != 0 {
				t.Fatalf("invalid directory bounds reached SQL: query=%+v queries=%d err=%v", scenario.query, trace.queries.Load(), err)
			}
		})
	}
}
