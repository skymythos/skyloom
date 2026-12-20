package agentconversationv1

import (
	"encoding/json"
	"math"
	"testing"
)

func TestConversationListQueryBounds(t *testing.T) {
	archivedOnly := true
	for _, test := range []struct {
		query ConversationListQuery
		valid bool
	}{
		{ConversationListQuery{Limit: 1}, true},
		{ConversationListQuery{Limit: 100, Offset: 1000, Archived: &archivedOnly}, true},
		{ConversationListQuery{Limit: 1, Offset: math.MaxInt - 1}, true},
		{ConversationListQuery{Limit: 0}, false},
		{ConversationListQuery{Limit: -1}, false},
		{ConversationListQuery{Limit: 101}, false},
		{ConversationListQuery{Limit: 1, Offset: -1}, false},
		{ConversationListQuery{Limit: 1, Offset: math.MaxInt}, false},
	} {
		if got := test.query.Valid(); got != test.valid {
			t.Errorf("query=%+v valid=%t want=%t", test.query, got, test.valid)
		}
	}

	raw, err := json.Marshal(Conversation{
		ID:                 "conv-1",
		Archived:           true,
		LastMessagePreview: "last preview",
	})
	if err != nil {
		t.Fatalf("marshal conversation: %v", err)
	}
	var decoded Conversation
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal conversation: %v", err)
	}
	if !decoded.Archived || decoded.LastMessagePreview != "last preview" {
		t.Fatalf("decoded=%+v, want archived=true and lastMessagePreview", decoded)
	}
}
