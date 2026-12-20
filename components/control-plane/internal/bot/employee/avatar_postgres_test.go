package employee

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAvatarPostgresUpgradeAndPersistence(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `ALTER TABLE fusion_employee DROP COLUMN avatar_preset; INSERT INTO fusion_employee(employee_id,owner_user_id,kind,display_name,lifecycle,revision,created_at,updated_at) VALUES('employee','alice','professional','Reviewer','active',1,now(),now())`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = pool.Exec(t.Context(), SchemaSQL); err != nil {
			t.Fatal(err)
		}
	}
	store := NewPostgresStore(pool)
	legacy, err := store.Get(t.Context(), "alice", "employee")
	if err != nil || legacy.AvatarPreset != "" || legacy.Revision != 1 {
		t.Fatalf("legacy = %#v %v", legacy, err)
	}
	service := New(Config{Store: store})
	request := SetAvatarRequest{EmployeeID: "employee", ExpectedRevision: 1, AvatarPreset: "cloud-violet"}
	saved, err := service.SetAvatar(t.Context(), iam.Principal{SubjectID: "alice"}, "avatar", request)
	if err != nil || saved.Revision != 2 {
		t.Fatalf("save = %#v %v", saved, err)
	}
	loaded, err := store.Get(t.Context(), "alice", "employee")
	if err != nil || loaded.AvatarPreset != "cloud-violet" {
		t.Fatalf("load = %#v %v", loaded, err)
	}
	replay, err := service.SetAvatar(t.Context(), iam.Principal{SubjectID: "alice"}, "avatar", request)
	if err != nil || replay.AvatarPreset != loaded.AvatarPreset || replay.Revision != 2 {
		t.Fatalf("replay = %#v %v", replay, err)
	}
	if _, err = service.SetAvatar(t.Context(), iam.Principal{SubjectID: "bob"}, "foreign", request); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign = %v", err)
	}
	retired, err := service.Retire(t.Context(), iam.Principal{SubjectID: "alice"}, "retire", LifecycleRequest{EmployeeID: "employee", ExpectedRevision: 2})
	if err != nil || retired.AvatarPreset != "cloud-violet" {
		t.Fatalf("retire = %#v %v", retired, err)
	}
	restored, err := service.Restore(t.Context(), iam.Principal{SubjectID: "alice"}, "restore", LifecycleRequest{EmployeeID: "employee", ExpectedRevision: 3})
	if err != nil || restored.AvatarPreset != "cloud-violet" {
		t.Fatalf("restore = %#v %v", restored, err)
	}
}
