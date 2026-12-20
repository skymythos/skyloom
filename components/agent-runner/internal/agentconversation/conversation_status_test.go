package agentconversation

import (
	"encoding/json"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestConversationListAndDetailProjectStatus(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()

	cases := []struct {
		id         string
		turnStatus string
		extraSQL   string
		wantActive int
		wantLast   string
		wantState  string
	}{
		{id: "c-queued", turnStatus: "queued", wantActive: 1, wantLast: "queued", wantState: "queued"},
		{id: "c-running", turnStatus: "running", wantActive: 1, wantLast: "running", wantState: "running"},
		{
			id: "c-wait", turnStatus: "running",
			extraSQL:   `INSERT INTO user_questions(id,conversation,turn,workspace,state,wait_state,expires_at,created_at,document) VALUES('uq-1','c-wait','turn-c-wait','workspace','pending','waiting',9999999999,1,'{"id":"uq-1","userId":"owner","workspaceId":"workspace","conversationId":"c-wait","parentTurnId":"turn-c-wait","state":"pending","waitState":"waiting"}')`,
			wantActive: 1, wantLast: "running", wantState: "waiting_input",
		},
		{
			id: "c-prop", turnStatus: "succeeded",
			extraSQL:   `INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES('prop-1','c-prop','proposal',1,'{"status":"pending"}')`,
			wantActive: 0, wantLast: "succeeded", wantState: "awaiting_approval",
		},
		{
			id: "c-perm", turnStatus: "running",
			extraSQL:   `INSERT INTO permission_requests(id,conversation,turn,workspace,state,wait_state,created_at,document) VALUES('perm-1','c-perm','turn-c-perm','workspace','pending','waiting',1,'{}')`,
			wantActive: 1, wantLast: "running", wantState: "awaiting_approval",
		},
		{id: "c-failed", turnStatus: "failed", wantActive: 0, wantLast: "failed", wantState: "failed"},
		{id: "c-canceled", turnStatus: "canceled", wantActive: 0, wantLast: "canceled", wantState: "canceled"},
		{id: "c-done", turnStatus: "succeeded", wantActive: 0, wantLast: "succeeded", wantState: ""},
	}

	for _, tc := range cases {
		insertDirectoryConversation(t, s, tc.id, "workspace", "2026-12-07T12:00:00Z")
		turnDoc := encode(api.Turn{ID: "turn-" + tc.id, ConversationID: tc.id, WorkspaceID: "workspace", UserID: "owner", Status: tc.turnStatus})
		if _, err := s.db.ExecContext(ctx, `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,1)`, "turn-"+tc.id, tc.id, turnDoc, tc.turnStatus); err != nil {
			t.Fatalf("insert turn %s: %v", tc.id, err)
		}
		if tc.extraSQL == "" {
			continue
		}
		if _, err := s.db.ExecContext(ctx, tc.extraSQL); err != nil {
			t.Fatalf("extraSQL %s: %v", tc.id, err)
		}
	}

	listed, err := s.List(ctx, "workspace")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	page, err := s.ListPage(ctx, "workspace", api.ConversationListQuery{Limit: 50})
	if err != nil {
		t.Fatalf("ListPage: %v", err)
	}
	listMap := make(map[string]api.Conversation, len(listed))
	for _, item := range listed {
		listMap[item.ID] = item
	}
	pageMap := make(map[string]api.Conversation, len(page.Items))
	for _, item := range page.Items {
		pageMap[item.ID] = item
	}

	for _, tc := range cases {
		for label, got := range map[string]api.Conversation{
			"List":     listMap[tc.id],
			"ListPage": pageMap[tc.id],
		} {
			if got.RunningTurnCount != tc.wantActive || got.LastTurnStatus != tc.wantLast || got.ExecutionState != tc.wantState {
				t.Fatalf("%s %s = (active=%d last=%q state=%q), want (active=%d last=%q state=%q)",
					label, tc.id, got.RunningTurnCount, got.LastTurnStatus, got.ExecutionState,
					tc.wantActive, tc.wantLast, tc.wantState)
			}
		}
		detail, err := s.Detail(ctx, "workspace", tc.id)
		if err != nil {
			t.Fatalf("Detail %s: %v", tc.id, err)
		}
		if detail.Conversation.RunningTurnCount != tc.wantActive || detail.Conversation.LastTurnStatus != tc.wantLast || detail.Conversation.ExecutionState != tc.wantState {
			t.Fatalf("Detail %s = %+v, want (active=%d last=%q state=%q)", tc.id, detail.Conversation, tc.wantActive, tc.wantLast, tc.wantState)
		}
		detailPage, err := s.DetailPage(ctx, "workspace", tc.id, api.HistoryQuery{Limit: 10})
		if err != nil {
			t.Fatalf("DetailPage %s: %v", tc.id, err)
		}
		if detailPage.Conversation.RunningTurnCount != tc.wantActive || detailPage.Conversation.LastTurnStatus != tc.wantLast || detailPage.Conversation.ExecutionState != tc.wantState {
			t.Fatalf("DetailPage %s = %+v, want (active=%d last=%q state=%q)", tc.id, detailPage.Conversation, tc.wantActive, tc.wantLast, tc.wantState)
		}
		var docRaw []byte
		if err := s.db.QueryRowContext(ctx, `SELECT document FROM conversations WHERE id=?`, tc.id).Scan(&docRaw); err != nil {
			t.Fatalf("raw conversation %s: %v", tc.id, err)
		}
		var persisted map[string]any
		if err := json.Unmarshal(docRaw, &persisted); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.id, err)
		}
		if persisted["executionState"] != nil || persisted["lastTurnStatus"] != nil {
			t.Fatalf("derived fields persisted for %s: %s", tc.id, string(docRaw))
		}
	}
}
