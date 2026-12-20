package groupchat

import (
	"errors"
	"testing"
)

func TestCollectedInvocationRejectsForeignOwnerBodyOutageAndMessageTampering(t *testing.T) {
	s, b, p, _ := serviceFixture(t)
	r := collectionRequest()
	if _, err := s.Collect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	g, err := s.EnsureVerifiedChannel(t.Context(), p, r.Channel, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	q := IngressRequest{Channel: r.Channel, ExternalAuthor: &r.Author, ExternalMessageID: r.ExternalMessageID, Text: r.Text, TargetActorID: "employee", Invocation: &InvocationSource{Provider: "lark", InstallationID: r.Channel.InstallationID, ExternalGroupID: r.Channel.ExternalGroupID, ExternalMessageID: r.ExternalMessageID, SenderID: r.Author.Subject, TenantID: r.Author.TenantID, AppID: r.Author.AppID}}
	if _, err = s.Ingress(t.Context(), person("foreign-owner", "workspace-a"), q); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	q.Text = "tampered"
	if _, err = s.Ingress(t.Context(), p, q); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	q.Text = r.Text
	b.fail = true
	if _, err = s.Ingress(t.Context(), p, q); !errors.Is(err, ErrWaitingContext) {
		t.Fatal(err)
	}
	b.fail = false
	q.ExternalMessageID = "absent"
	q.Invocation.ExternalMessageID = "absent"
	if _, err = s.Ingress(t.Context(), p, q); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_invocations WHERE group_id=$1`, g.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("rejected input queued a task", count, err)
	}
}
