package employee

import (
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"

	"github.com/jackc/pgx/v5/pgxpool"
)

// 复制必须在新员工上持久化归属与来源，并让归属 Workspace 成员读到定义，同时不改写直接雇佣的原实例。
func TestPostgresCopyPersistsProvenanceAndWorkspaceVisibility(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO fusion_employee(employee_id,owner_user_id,kind,display_name,lifecycle,revision,configuration,template_id,read_only,created_at,updated_at) VALUES('source','alice','professional','源员工','active',1,'{"instructions":"原指令","capabilities":[]}','template','true',now(),now())`)
	if err != nil {
		t.Fatal(err)
	}
	learning := &copyLearningRecorder{}
	store := NewPostgresStore(pool)
	service := New(Config{Store: store, LearningCopier: learning})
	alice := iamPrincipal("alice", "ws")
	view, err := service.Copy(t.Context(), alice, "copy", CopyRequest{SourceEmployeeID: "source", DisplayName: "复制员工", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil {
		t.Fatal(err)
	}
	if view.EmployeeID == "source" || view.SourceEmployeeID != "source" || view.AuthoringWorkspaceID != "ws" || view.AuthorUserID != "alice" || view.ReadOnly || !view.CanMaintain {
		t.Fatalf("copy view = %#v", view)
	}
	if len(learning.calls) != 1 || learning.calls[0] != [2]string{"source", view.EmployeeID} {
		t.Fatalf("learning copy = %#v", learning.calls)
	}
	source, err := store.Get(t.Context(), "alice", "source")
	if err != nil || !source.ReadOnly || source.Configuration == nil || source.Configuration.Instructions != "原指令" || source.SourceEmployeeID != "" {
		t.Fatalf("source rewritten = %#v %v", source, err)
	}
	member := iam.Principal{SubjectID: "bob", Status: iam.UserActive, Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	visible, err := service.Get(t.Context(), member, view.EmployeeID, ExecutionScope{WorkspaceID: "ws"})
	if err != nil || visible.DisplayName != "复制员工" || visible.SourceEmployeeID != "source" {
		t.Fatalf("workspace visibility = %#v %v", visible, err)
	}
}
