package collaborationrun

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type groupCleanupBodies struct{}

func (groupCleanupBodies) Put(context.Context, string, []byte, string) (string, error) {
	return "", nil
}

func (groupCleanupBodies) Get(context.Context, string, int64) ([]byte, error) {
	return nil, nil
}

func newGroupCleanupFixture(t *testing.T) (*harness, []string, []Root) {
	t.Helper()
	h := newHarness(t)
	groups, err := groupchat.New(h.ctx, h.pool, groupCleanupBodies{})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-1", Status: identity.UserActive, WorkspaceIDs: []string{"ws-1"}}
	ids := make([]string, 0, 3)
	for _, name := range []string{"canonical", "alias", "other"} {
		group, err := groups.Create(h.ctx, principal, groupchat.CreateRequest{Name: name, WorkspaceID: "ws-1", IdempotencyKey: name})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, group.ID)
	}
	roots := []Root{h.openRoot("canonical", "one"), h.openRoot("alias", "two"), h.openRoot("other", "three"), h.openRoot("private", "four")}
	for i := range ids {
		if _, err := h.pool.Exec(h.ctx, `UPDATE collaboration_roots SET audience_kind='group',audience_id=$2 WHERE id=$1`, roots[i].ID, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = h.pool.Exec(h.ctx, `INSERT INTO fusion_group_aliases(alias_group_id,group_id,canonical_audience_revision) VALUES($1,$2,1)`, ids[1], ids[0]); err != nil {
		t.Fatal(err)
	}
	if err = h.repo.MigrateGroupCleanup(h.ctx); err != nil {
		t.Fatal(err)
	}
	return h, ids, roots
}

func TestGroupCleanupPostgresKeepsPrivateSourcesAndOtherGroups(t *testing.T) {
	h, groups, roots := newGroupCleanupFixture(t)
	insertCleanupSnapshot(t, h, "into-group", roots[3].ID, roots[0].ID, groups[0])
	insertCleanupSnapshot(t, h, "other-copy", roots[0].ID, roots[2].ID, groups[2])
	seedCleanupNonCascadeChildren(t, h, roots[0])
	if _, err := h.pool.Exec(h.ctx, `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, groups[0]); err != nil {
		t.Fatal(err)
	}
	scope, err := h.repo.CollectGroupScope(h.ctx, groups[0])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{roots[0].ID, roots[1].ID}
	sort.Strings(want)
	if !reflect.DeepEqual(scope.RootIDs, want) || len(scope.GroupIDs) != 2 {
		t.Fatalf("incorrect cleanup scope: %+v", scope)
	}
	if err := h.repo.DeleteGroupData(h.ctx, groups[0]); err != nil {
		t.Fatal(err)
	}
	for _, root := range roots[:2] {
		if _, err := h.repo.GetRoot(h.ctx, root.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("dissolved group root remains: %v", err)
		}
	}
	for _, root := range roots[2:] {
		if _, err := h.repo.GetRoot(h.ctx, root.ID); err != nil {
			t.Fatalf("private/other group root deleted: %v", err)
		}
	}
	var source *string
	var content string
	if err := h.pool.QueryRow(h.ctx, `SELECT source_root_id,content_text FROM collaboration_share_snapshots WHERE id='other-copy'`).Scan(&source, &content); err != nil || source != nil || content != "owned copy" {
		t.Fatalf("other group copy lost: source=%v content=%q error=%v", source, content, err)
	}
	if err := h.repo.DeleteGroupData(h.ctx, groups[0]); err != nil {
		t.Fatalf("repeated cleanup failed: %v", err)
	}
}

func insertCleanupSnapshot(t *testing.T, h *harness, id, source, root, group string) {
	t.Helper()
	_, err := h.pool.Exec(h.ctx, `INSERT INTO collaboration_share_snapshots(id,command_id,owner_user_id,source_root_id,group_root_id,content_digest,content_version,target_audience_id,content_text,created_at) VALUES($1,$1,'user-1',$2,$3,'digest','1',$4,'owned copy',now())`, id, source, root, group)
	if err != nil {
		t.Fatal(err)
	}
}

func seedCleanupNonCascadeChildren(t *testing.T, h *harness, root Root) {
	t.Helper()
	_, err := h.pool.Exec(h.ctx, `INSERT INTO collaboration_coordinator_activations(id,root_id,session_id,invocation_id,target,state) VALUES('cleanup-activation',$1,'session','cleanup-invocation','{}','queued') ON CONFLICT DO NOTHING`, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.pool.Exec(h.ctx, `INSERT INTO collaboration_thread_executions(id,root_id,owner_user_id,workspace_id,parent_conversation_id,source_turn_id,conversation_id,turn_id,target,start_key,request_digest,state) VALUES('cleanup-thread',$1,'user-1','ws-1','parent','source','thread','turn','{}','start','digest','accepted')`, root.ID)
	if err != nil {
		t.Fatal(err)
	}
}

func TestGroupCleanupPostgresRejectsLateRootAndChildren(t *testing.T) {
	h, groups, roots := newGroupCleanupFixture(t)
	if _, err := h.repo.CollectGroupScope(h.ctx, groups[0]); !errors.Is(err, ErrForbidden) {
		t.Fatalf("live group cleanup allowed: %v", err)
	}
	if _, err := h.pool.Exec(h.ctx, `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, groups[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.CollectGroupScope(h.ctx, groups[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(h.ctx, `UPDATE collaboration_roots SET stop_reason='late' WHERE id=$1`, roots[1].ID); err == nil {
		t.Fatal("alias root update escaped dissolution fence")
	}
	if err := h.repo.DeleteGroupData(h.ctx, groups[0]); err != nil {
		t.Fatal(err)
	}
	_, err := h.pool.Exec(h.ctx, `INSERT INTO collaboration_outbox(root_id,event_key,event_type,lease_until) VALUES($1,'late','late',now())`, roots[0].ID)
	if err == nil {
		t.Fatal("outbox without FK resurrected group data")
	}
	proof := RootProof{OrganizationID: "org-1", WorkspaceID: "ws-1", OwnerUserID: "user-1", ConversationID: "late", RootRequestKey: "late", ProofDigest: "late", Source: SourceWebTurn, TurnID: "late", MessageID: "late", CoordinatorID: "coordinator", Project: ProjectRef{Authority: ProjectConversationWorkspace, ID: "late"}, Audience: Audience{Kind: AudienceGroup, ID: groups[1]}}
	if _, _, err := h.repo.OpenRoot(h.ctx, OpenRootInput{BudgetMode: BudgetNone, Proof: proof}); err == nil {
		t.Fatal("late root recreated alias group work")
	}
}
