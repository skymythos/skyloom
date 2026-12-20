package documentsync_test

import (
	"context"
	"errors"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

func TestTaskRepositoryCapabilitiesCASAndScopeCloning(t *testing.T) {
	runTaskRepositoryContract(t, knowledgesynctest.NewMemoryRepository())
}

func TestTaskPostgresCapabilitiesCASAndScopeCloning(t *testing.T) {
	repository, _ := taskPostgres(t, 2)
	runTaskRepositoryContract(t, repository)
}

func runTaskRepositoryContract(t *testing.T, repository documentsync.TaskRepository) {
	t.Helper()
	for _, id := range []string{"enterprise:org:lark", "git-config"} {
		value, err := repository.SaveCapability(t.Context(), documentsync.Capability{ConnectorID: id, DocumentSyncEnabled: true}, 0)
		if err != nil || value.Revision != 1 {
			t.Fatalf("initial capability=%#v %v", value, err)
		}
		if _, err = repository.SaveCapability(t.Context(), value, 0); !errors.Is(err, documentsync.ErrRevision) {
			t.Fatalf("duplicate capability=%v", err)
		}
		value.DocumentSyncEnabled = false
		value, err = repository.SaveCapability(t.Context(), value, value.Revision)
		if err != nil || value.Revision != 2 {
			t.Fatalf("updated capability=%#v %v", value, err)
		}
	}
	capabilities, err := repository.ListCapabilities(t.Context())
	if err != nil || len(capabilities) != 2 || capabilities[0].ConnectorID != "enterprise:org:lark" {
		t.Fatalf("capabilities=%#v %v", capabilities, err)
	}
	if _, err = repository.SaveCapability(t.Context(), documentsync.Capability{}, 0); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("empty capability=%v", err)
	}
	root := saveTaskRoot(t, repository, "task")
	root.Task.Selection = documentsync.Selection{Rules: []documentsync.SelectionRule{{ID: "drive:root", Include: true}, {ID: "drive:excluded", Include: false}, {ID: "docx:child", Include: true}}, Labels: map[string]string{"drive:root": "Root"}}
	root.Task.OrganizationID = "org"
	root.Task.ExecutionAfter = time.Now().UTC().Truncate(time.Microsecond)
	root, err = repository.SaveRoot(t.Context(), root, root.Revision)
	if err != nil {
		t.Fatal(err)
	}
	root.Task.Selection.Rules[0].ID = "mutated"
	root.Task.Selection.Labels["drive:root"] = "mutated"
	stored, err := repository.GetRoot(t.Context(), root.ID)
	if err != nil || stored.Task.Selection.Rules[0].ID != "drive:root" || stored.Task.Selection.Labels["drive:root"] != "Root" || stored.Task.OrganizationID != "org" || stored.Task.ExecutionAfter.IsZero() {
		t.Fatalf("stored=%#v %v", stored, err)
	}
	if _, err = repository.MutateRoot(t.Context(), root.ID, nil); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("nil mutation=%v", err)
	}
	if _, err = repository.MutateRoot(t.Context(), root.ID, func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) {
		value.ID = "other"
		return value, nil
	}); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("different root=%v", err)
	}
	if _, err = repository.MutateRoot(t.Context(), "missing", func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) { return value, nil }); !errors.Is(err, documentsync.ErrNotFound) {
		t.Fatalf("missing root=%v", err)
	}
	err = repository.WithRootWrite(t.Context(), root.ID, func(ctx context.Context) error {
		return repository.WithRootWrite(ctx, "other", func(context.Context) error { return nil })
	})
	if !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("cross root nested=%v", err)
	}
	if err = repository.WithRootWrite(t.Context(), root.ID, nil); !errors.Is(err, documentsync.ErrInvalid) {
		t.Fatalf("nil writer=%v", err)
	}
	roots, err := repository.ListRoots(t.Context())
	if err != nil || len(roots) != 1 {
		t.Fatalf("roots=%#v %v", roots, err)
	}
	for _, limit := range []int{0, 1001} {
		if _, err = repository.ListRecentRuns(t.Context(), root.ID, limit); !errors.Is(err, documentsync.ErrInvalid) {
			t.Fatalf("limit %d=%v", limit, err)
		}
	}
}

func TestTaskConfigurationValidatesRulesAndTargetScope(t *testing.T) {
	base := documentsync.TaskConfig{Name: "Task", SourceType: "lark", ConnectorID: "enterprise:org:lark", OwnerUserID: "owner", KnowledgeBaseID: "kb", Frequency: "15", Selection: documentsync.Selection{Include: []string{"drive:root"}}}
	cases := []struct {
		name   string
		change func(*documentsync.TaskConfig)
	}{
		{"empty name", func(v *documentsync.TaskConfig) { v.Name = "" }},
		{"empty owner", func(v *documentsync.TaskConfig) { v.OwnerUserID = "" }},
		{"missing connector", func(v *documentsync.TaskConfig) { v.ConnectorID = "" }},
		{"unknown source", func(v *documentsync.TaskConfig) { v.SourceType = "unknown" }},
		{"invalid frequency", func(v *documentsync.TaskConfig) { v.Frequency = "1" }},
		{"empty includes", func(v *documentsync.TaskConfig) { v.Selection.Include = nil }},
		{"invalid include", func(v *documentsync.TaskConfig) { v.Selection.Include = []string{""} }},
		{"missing rules id", func(v *documentsync.TaskConfig) { v.Selection.Rules = []documentsync.SelectionRule{{Include: true}} }},
		{"no included rules", func(v *documentsync.TaskConfig) { v.Selection.Rules = []documentsync.SelectionRule{{ID: "root"}} }},
		{"too many rules", func(v *documentsync.TaskConfig) { v.Selection.Rules = make([]documentsync.SelectionRule, 201) }},
		{"api missing name", func(v *documentsync.TaskConfig) { v.SourceType = "api"; v.Frequency = "push" }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			value := *documentsync.CloneTask(&base)
			test.change(&value)
			if !errors.Is(value.Validate(), documentsync.ErrInvalid) {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
	for _, folder := range []string{"../escape", "/absolute", "bad\\path", "a//b", ".", "..", "nul\x00"} {
		value := base
		value.FolderPath = folder
		if value.Validate() == nil {
			t.Fatalf("accepted folder %q", folder)
		}
	}
	base.Selection = documentsync.Selection{Include: []string{""}, Rules: []documentsync.SelectionRule{{ID: "root", Include: true}}}
	if err := base.Validate(); err != nil {
		t.Fatalf("rules are authoritative: %v", err)
	}
	first := documentsync.SourceRoot{Task: &base}
	other := documentsync.CloneRoot(first)
	other.Task.KnowledgeBaseID = "other"
	if first.TargetScope() == other.TargetScope() {
		t.Fatal("knowledge scopes collide")
	}
	other = documentsync.CloneRoot(first)
	other.Task.FolderPath = "folder"
	if first.TargetScope() == other.TargetScope() {
		t.Fatal("folder scopes collide")
	}
}

func TestTaskTerminalRecorderPersistsOnce(t *testing.T) {
	checkTerminalRecorder(t, knowledgesynctest.NewMemoryRepository())
}

func TestTaskPostgresTerminalRecorderPersistsOnce(t *testing.T) {
	repository, _ := taskPostgres(t, 2)
	checkTerminalRecorder(t, repository)
}

func checkTerminalRecorder(t *testing.T, repository documentsync.TaskRepository) {
	t.Helper()
	root := saveTaskRoot(t, repository, "terminal")
	started := time.Now().UTC()
	lease, err := repository.AcquireLease(t.Context(), root.ID, "worker", started, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	run := documentsync.SyncRun{ID: "first", RootID: root.ID, StartedAt: started, Status: documentsync.RunRunning}
	root, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: root, Run: run, Expected: root.Revision, Lease: lease})
	if err != nil {
		t.Fatal(err)
	}
	recorder := repository.(documentsync.StoppedRunRecorder)
	if err = repository.ReleaseLease(t.Context(), lease); err != nil {
		t.Fatal(err)
	}
	run.Status, run.FinishedAt = documentsync.RunStopped, started.Add(time.Millisecond)
	if err = recorder.RecordStoppedRun(t.Context(), run, lease); err != nil {
		t.Fatal(err)
	}
	run.Status = documentsync.RunFailed
	if err = recorder.RecordStoppedRun(t.Context(), run, lease); err != nil {
		t.Fatal(err)
	}
	recent, err := repository.ListRecentRuns(t.Context(), root.ID, 1)
	if err != nil || len(recent) != 1 || recent[0].Status != documentsync.RunStopped {
		t.Fatalf("terminal overwritten=%#v %v", recent, err)
	}
	currentLease, err := repository.AcquireLease(t.Context(), root.ID, "next", started, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = recorder.RecordStoppedRun(t.Context(), run, lease); !errors.Is(err, documentsync.ErrLeaseLost) {
		t.Fatalf("other owner allowed=%v", err)
	}
	second := documentsync.SyncRun{ID: "second", RootID: root.ID, StartedAt: started.Add(time.Second), FinishedAt: started.Add(2 * time.Second), Status: documentsync.RunSucceeded}
	root, err = repository.Commit(t.Context(), documentsync.CommitRequest{Root: root, Run: second, Expected: root.Revision, Lease: currentLease})
	if err != nil {
		t.Fatal(err)
	}
	recent, err = repository.ListRecentRuns(t.Context(), root.ID, 1)
	if err != nil || len(recent) != 1 || recent[0].ID != "second" {
		t.Fatalf("recent=%#v %v", recent, err)
	}
	run.ID = "missing"
	if err = recorder.RecordStoppedRun(t.Context(), run, currentLease); err != nil {
		t.Fatalf("missing terminal=%v", err)
	}
}
