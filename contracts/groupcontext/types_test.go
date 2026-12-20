package groupcontext

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExternalParticipantsRemainSeparateFromFusionPrincipals(t *testing.T) {
	e := Event{MessageID: "message", Seq: 1, Revision: 1, Source: "im", Text: "发言", ExternalAuthor: &ExternalAuthor{Provider: "lark", TenantID: "tenant", AppID: "app", Subject: "unbound"}}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var replay Event
	if err = json.Unmarshal(raw, &replay); err != nil || replay.SenderID != "" || replay.AuthorLabel() != "lark:unbound" {
		t.Fatal(replay, err)
	}
	s := Snapshot{Messages: []Event{e}}
	original := SnapshotDigest(s)
	s.Messages[0].ExternalAuthor.Subject = "another-person"
	if SnapshotDigest(s) == original {
		t.Fatal("snapshot did not bind external authorship")
	}
	e = Event{SenderID: "fusion-owner"}
	raw, err = json.Marshal(e)
	if err != nil || strings.Contains(string(raw), "externalAuthor") || strings.Contains(string(raw), "unsupportedContent") || e.AuthorLabel() != "fusion-owner" {
		t.Fatal(string(raw), err)
	}
}
