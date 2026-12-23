package groupchat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type lifecycleBodies struct {
	*fileBodies
	failDelete bool
}

func (b *lifecycleBodies) DeleteGroupContent(_ context.Context, id string) error {
	if b.failDelete {
		return errors.New("object store unavailable")
	}
	return os.RemoveAll(filepath.Join(b.root, "org", "groupchats", id))
}

func TestGroupAdministratorTransferUsesCurrentWritableMembers(t *testing.T) {
	s, _, alice, g := serviceFixture(t)
	bob := person("bob", "workspace-b")
	var err error
	g, err = s.SetMember(t.Context(), alice, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: bob.SubjectID, WorkspaceID: "workspace-b", Read: true, Write: true, HistoryFrom: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.TransferAdministrator(t.Context(), bob, alice, g.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-admin transferred: %v", err)
	}
	if err = s.TransferAdministrator(t.Context(), alice, person("eve", "workspace-a"), g.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member became admin: %v", err)
	}
	if err = s.TransferAdministrator(t.Context(), alice, bob, g.ID); err != nil {
		t.Fatal(err)
	}
	current, err := s.Get(t.Context(), bob, g.ID)
	if err != nil || current.OwnerID != bob.SubjectID || current.AudienceRevision != g.AudienceRevision+1 {
		t.Fatalf("transfer: %+v %v", current, err)
	}
	if err = s.ClaimAdministrator(t.Context(), alice, g.ID); err != nil {
		t.Fatal(err)
	}
	current, _ = s.Get(t.Context(), alice, g.ID)
	if current.OwnerID != bob.SubjectID {
		t.Fatal("claim replaced existing administrator")
	}
	if err = s.TransferAdministrator(t.Context(), alice, bob, g.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("former administrator retained authority: %v", err)
	}
}

func TestConfirmedDissolutionPurgesOnlyGroupAndBlocksLateMessages(t *testing.T) {
	s, files, alice, other := serviceFixture(t)
	bodies := &lifecycleBodies{fileBodies: files}
	s.bodies = bodies
	channel := Channel{NamespaceID: "org", Provider: "lark", InstallationID: "app-a", ExternalGroupID: "chat-a"}
	g, err := s.EnsureVerifiedChannel(t.Context(), alice, channel, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	send(t, s, alice, g, "group-message", "shared group text")
	send(t, s, alice, other, "private-message", "other retained text")
	id, err := s.ConfirmChannelDissolved(t.Context(), channel)
	if err != nil || id != g.ID {
		t.Fatalf("confirmation: %s %v", id, err)
	}
	if _, err = s.Get(t.Context(), alice, g.ID); !errors.Is(err, ErrDissolved) {
		t.Fatalf("dissolved read: %v", err)
	}
	if _, err = s.Send(t.Context(), alice, SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "late", IdempotencyKey: "late"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("late write: %v", err)
	}
	bodies.failDelete = true
	if err = s.DeleteGroupData(t.Context(), g.ID); err == nil {
		t.Fatal("failed object removal committed metadata purge")
	}
	var count int
	if err = s.db.QueryRow(t.Context(), `SELECT count(*) FROM fusion_group_chats WHERE id=$1`, g.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("scope lost before retry: %d %v", count, err)
	}
	bodies.failDelete = false
	if err = s.DeleteGroupData(t.Context(), g.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteGroupData(t.Context(), g.ID); err != nil {
		t.Fatalf("idempotent purge: %v", err)
	}
	if _, err = s.EnsureVerifiedChannel(t.Context(), alice, channel, "workspace-a"); !errors.Is(err, ErrDissolved) {
		t.Fatalf("late message recreated group: %v", err)
	}
	if _, err = s.Get(t.Context(), alice, other.ID); err != nil {
		t.Fatalf("other group removed: %v", err)
	}
	if _, err = os.Stat(filepath.Join(files.root, "org", "groupchats", g.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("content retained: %v", err)
	}
	if err = s.RequireDissolved(t.Context(), g.ID); err != nil {
		t.Fatal("permanent tombstone removed")
	}
}

func TestDissolutionBeforeFirstCollectionCannotRecreateGroup(t *testing.T) {
	s, _, alice, _ := serviceFixture(t)
	channel := Channel{NamespaceID: "org", Provider: "lark", InstallationID: "app-a", ExternalGroupID: "never-seen-chat"}
	id, err := s.ConfirmChannelDissolved(t.Context(), channel)
	if err != nil || id == "" {
		t.Fatal(err)
	}
	if _, err = s.EnsureVerifiedChannel(t.Context(), alice, channel, "workspace-a"); !errors.Is(err, ErrDissolved) {
		t.Fatalf("late identity creation: %v", err)
	}
	_, err = s.Collect(t.Context(), CollectRequest{Channel: channel, Author: gc.ExternalAuthor{Provider: "lark", TenantID: "tenant", AppID: "app-a", Subject: "external-user"}, ExternalMessageID: "late", Text: "late message"})
	if !errors.Is(err, ErrDissolved) {
		t.Fatalf("late collection: %v", err)
	}
}
