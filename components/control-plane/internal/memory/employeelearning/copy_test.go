package employeelearning

import (
	"context"
	"errors"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// copyDirectoryFixture 在基础目录上增加可复制的目标员工，其余查询保持原测试语义。
type copyDirectoryFixture struct{ employeeDirectoryFixture }

func (copyDirectoryFixture) Get(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	if id == "target" && p.SubjectID == "alice" {
		return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: p.SubjectID, Kind: employee.Professional, Lifecycle: employee.Active, Revision: 1}}, nil
	}
	return employeeDirectoryFixture{}.Get(ctx, p, id, scope)
}

func newCopyLearningFixture(t *testing.T) *learningFixture {
	t.Helper()
	f := &learningFixture{root: t.TempDir(), now: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC), sources: &sourcesFixture{values: map[Source]ResolvedSource{}, denied: map[Source]bool{}}, p: iam.Principal{SubjectID: "alice", Status: iam.UserActive, WorkspaceIDs: []string{"ws-one"}}}
	f.store = memstore.New()
	backend, err := recordstest.New(recordstest.Config{Root: f.root, Now: func() time.Time { return f.now }})
	if err != nil {
		t.Fatal(err)
	}
	f.s, err = New(Config{Memory: f.store, Records: backend, Employees: copyDirectoryFixture{}, Sources: f.sources, Distiller: memorytest.NativeDistiller(f.store, distillerFixture{}), Now: func() time.Time { return f.now }})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCopyLearningFreezesWorkAndExperienceWithoutRewritingSource(t *testing.T) {
	f := newCopyLearningFixture(t)
	ctx := context.Background()
	original := f.candidate(t)
	if err := f.s.CopyLearning(ctx, f.p, "root", "target"); err != nil {
		t.Fatal(err)
	}
	copied, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "target"})
	if err != nil || len(copied.Items) != 1 {
		t.Fatalf("copied experience %#v %v", copied, err)
	}
	value := copied.Items[0]
	if value.EmployeeID != "target" || value.ID == "" || value.ID == original.ID || value.Title != original.Title || value.Content != original.Content {
		t.Fatalf("copied experience = %#v; original = %#v", value, original)
	}
	if len(value.EvidenceIDs) != 1 || value.EvidenceIDs[0] != original.EvidenceIDs[0] {
		t.Fatalf("copied evidence refs = %#v", value.EvidenceIDs)
	}
	source, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "root"})
	if err != nil || len(source.Items) != 1 || source.Items[0].EmployeeID != "root" || source.Items[0].Revision != original.Revision || source.Items[0].Content != original.Content {
		t.Fatalf("source rewritten %#v %v", source, err)
	}
	sourceWork, err := f.s.Evidence(ctx, f.p, "root")
	if err != nil || len(sourceWork) != 1 || sourceWork[0].EmployeeID != "root" {
		t.Fatalf("source work rewritten %#v %v", sourceWork, err)
	}
	copiedWork, err := f.s.WorkRecords(ctx, f.p, employee.WorkRecordsQuery{EmployeeID: "target"})
	if err != nil || len(copiedWork.Items) != 1 || copiedWork.Items[0].WorkID != "work-one" {
		t.Fatalf("copied work = %#v %v", copiedWork, err)
	}
	if err = f.s.CopyLearning(ctx, f.p, "root", "target"); err != nil {
		t.Fatalf("repeat copy = %v", err)
	}
	again, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "target"})
	if err != nil || len(again.Items) != 1 {
		t.Fatalf("repeat duplicated experience %#v %v", again, err)
	}
	work, err := f.s.Evidence(ctx, f.p, "target")
	if err != nil || len(work) != 1 {
		t.Fatalf("repeat duplicated work %#v %v", work, err)
	}
}

func TestCopyLearningRequiresCurrentSourceAuthorization(t *testing.T) {
	f := newCopyLearningFixture(t)
	ctx := context.Background()
	f.candidate(t)
	bob := iam.Principal{SubjectID: "bob", Status: iam.UserActive, WorkspaceIDs: []string{"ws-one"}}
	if err := f.s.CopyLearning(ctx, bob, "root", "target"); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("cross owner copy = %v", err)
	}
	if err := f.s.CopyLearning(ctx, f.p, "root", "missing"); !errors.Is(err, employee.ErrNotFound) {
		t.Fatalf("missing target = %v", err)
	}
	if err := f.s.CopyLearning(ctx, f.p, "root", "target"); err != nil {
		t.Fatal(err)
	}
	f.sources.denied[Source{WorkspaceID: "ws-one", ProjectID: "project-one", ConversationID: "conversation", TurnID: "original"}] = true
	values, err := f.s.Experience(ctx, f.p, employee.ExperienceQuery{EmployeeID: "target"})
	if err != nil || len(values.Items) != 0 {
		t.Fatalf("revoked source still visible %#v %v", values, err)
	}
}
