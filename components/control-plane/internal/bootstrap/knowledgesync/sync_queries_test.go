package knowledgesync

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/knowledgesynctest"
)

func knowledgeSyncQueryRoot() documentsync.SourceRoot {
	return documentsync.SourceRoot{ID: "task", WorkspaceID: "ws", ConnectionID: "auth-owner", Provider: "feishu", ExternalRootID: "wiki:space", PollInterval: time.Hour, Revision: 7, Task: &documentsync.TaskConfig{Name: "知识同步", SourceType: "feishu", ConnectorID: "enterprise-feishu", AuthorizationID: "auth-owner", OwnerUserID: "owner", KnowledgeBaseID: "kb", FolderPath: "external", Frequency: "15", Selection: documentsync.Selection{Include: []string{"wiki:space"}, Exclude: []string{}, Labels: map[string]string{"wiki:space": "研发空间"}}}}
}

func knowledgeSyncQuerySource() knowledgeSyncSource {
	return knowledgeSyncSource{SourceType: "feishu", ConnectorID: "enterprise-feishu", Enabled: true, Exposed: true, DocumentSyncEnabled: true, Available: true, Authorization: &knowledgeSyncAuthorization{ID: "auth-owner", Status: "ready"}}
}

func TestKnowledgeSyncProjectedPhaseUsesCapabilityThenPauseThenActualAuthorization(t *testing.T) {
	t.Parallel()
	dependencyFailure := errors.New("dependency unavailable")
	for _, test := range []struct {
		name      string
		change    func(*documentsync.SourceRoot, *knowledgeSyncSource)
		sourceErr error
		phase     string
		wantError bool
	}{
		{"migration takes precedence", func(r *documentsync.SourceRoot, _ *knowledgeSyncSource) { r.Task.MigrationRequired = true }, dependencyFailure, "blocked", false},
		{"missing Connector", func(*documentsync.SourceRoot, *knowledgeSyncSource) {}, errKnowledgeSyncSourceUnavailable, "blocked", false},
		{"disabled before paused", func(r *documentsync.SourceRoot, s *knowledgeSyncSource) {
			r.Paused = true
			s.Available = false
			s.BlockedReason = "已停用"
		}, nil, "blocked", false},
		{"configuration revision requires confirmation", func(_ *documentsync.SourceRoot, s *knowledgeSyncSource) { s.ReconfirmationRequired = true }, nil, "paused", false},
		{"global disable before confirmation", func(_ *documentsync.SourceRoot, s *knowledgeSyncSource) {
			s.ReconfirmationRequired = true
			s.Available = false
			s.BlockedReason = "已停用"
		}, nil, "blocked", false},
		{"migration before confirmation", func(r *documentsync.SourceRoot, s *knowledgeSyncSource) {
			r.Task.MigrationRequired = true
			s.ReconfirmationRequired = true
		}, nil, "blocked", false},
		{"dependency errors remain errors", func(r *documentsync.SourceRoot, _ *knowledgeSyncSource) { r.Paused = true }, dependencyFailure, "", true},
		{"paused despite lost authorization", func(r *documentsync.SourceRoot, _ *knowledgeSyncSource) { r.Paused = true }, documentsync.ErrAuthorization, "paused", false},
		{"expired owner", func(*documentsync.SourceRoot, *knowledgeSyncSource) {}, documentsync.ErrAuthorization, "expired", false},
		{"missing grant", func(_ *documentsync.SourceRoot, s *knowledgeSyncSource) { s.Authorization = nil }, nil, "expired", false},
		{"different grant", func(_ *documentsync.SourceRoot, s *knowledgeSyncSource) { s.Authorization.ID = "other" }, nil, "expired", false},
		{"expired grant", func(_ *documentsync.SourceRoot, s *knowledgeSyncSource) { s.Authorization.Status = "expired" }, nil, "expired", false},
		{"API needs no grant", func(r *documentsync.SourceRoot, s *knowledgeSyncSource) {
			r.Task.SourceType = "api"
			s.Authorization = nil
		}, nil, "ready", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, source := knowledgeSyncQueryRoot(), knowledgeSyncQuerySource()
			test.change(&root, &source)
			phase, _, err := knowledgeSyncProjectedPhase(root, source, test.sourceErr, nil, 1)
			if phase != test.phase || (err != nil) != test.wantError {
				t.Fatalf("phase=%q err=%v, want %q error=%v", phase, err, test.phase, test.wantError)
			}
		})
	}
}

func TestKnowledgeSyncRunPhaseDoesNotConfuseOldOrStoppedRunsWithCurrentExecution(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, status, scan, phase string
		count                     int
		success, newGeneration    bool
	}{
		{"running requires active scan", "running", "", "ready", 1, false, false},
		{"active scan", "running", "run", "running", 0, false, false},
		{"partial", "partial", "", "partial", 0, false, false},
		{"failed", "failed", "", "failed", 0, false, false},
		{"first import", "", "", "waiting", 0, false, false},
		{"stopped without knowledge", "stopped", "", "waiting", 0, false, false},
		{"stopped after import", "stopped", "", "ready", 1, true, false},
		{"new configuration waits despite old success", "", "", "waiting", 1, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := knowledgeSyncQueryRoot()
			root.ScanRunID = test.scan
			if test.success {
				now := time.Now()
				root.LastSuccessAt = &now
			}
			if test.newGeneration {
				root.Task.ExecutionAfter = time.Now()
			}
			var run *documentsync.SyncRun
			if test.status != "" {
				run = &documentsync.SyncRun{Status: documentsync.RunStatus(test.status)}
			}
			if phase := knowledgeSyncRunPhase(root, run, test.count); phase != test.phase {
				t.Fatalf("phase=%s want=%s", phase, test.phase)
			}
		})
	}
}

func TestKnowledgeSyncDocumentCountsRetainQuarantineAndIsolateConnectionAndTarget(t *testing.T) {
	t.Parallel()
	root := knowledgeSyncQueryRoot()
	document := func(id, connection, scope, target string, state documentsync.DocumentState) documentsync.SourceDocument {
		return documentsync.SourceDocument{ID: id, ExternalDocumentID: id, ConnectionID: connection, TargetScope: scope, TargetDocumentID: target, State: state}
	}
	documents := []documentsync.SourceDocument{
		document("active", root.ConnectionID, root.TargetScope(), "target-1", documentsync.DocumentActive),
		document("quarantined", root.ConnectionID, root.TargetScope(), "target-2", documentsync.DocumentQuarantined),
		document("not-imported", root.ConnectionID, root.TargetScope(), "", documentsync.DocumentQuarantined),
		document("other-account", "another", root.TargetScope(), "target-3", documentsync.DocumentQuarantined),
		document("other-folder", root.ConnectionID, "other", "target-4", documentsync.DocumentQuarantined),
		document("archived", root.ConnectionID, root.TargetScope(), "target-5", documentsync.DocumentArchived),
	}
	run := &documentsync.SyncRun{Items: []documentsync.SyncItem{{ExternalDocumentID: "quarantined", Status: documentsync.ItemFailed}, {ExternalDocumentID: "new-failure", Status: documentsync.ItemFailed}}}
	count, failed := knowledgeSyncDocumentCounts(root, documents, run)
	if count != 3 || failed != 3 {
		t.Fatalf("documents=%d failed=%d", count, failed)
	}
	root.Task.MigrationRequired, root.ProjectID = true, "legacy-project"
	legacy := documentsync.SourceDocument{ConnectionID: root.ConnectionID, ProjectID: "legacy-project", TargetDocumentID: "legacy-target"}
	if count, _ := knowledgeSyncDocumentCounts(root, []documentsync.SourceDocument{legacy}, nil); count != 1 {
		t.Fatalf("legacy target-scope fallback count=%d", count)
	}
}

func TestKnowledgeSyncSourceDescriptionRetainsOrderedRulesAndActualConfiguration(t *testing.T) {
	t.Parallel()
	root := knowledgeSyncQueryRoot()
	root.Task.Repository = "team/handbook"
	root.Task.Selection = documentsync.Selection{Rules: []documentsync.SelectionRule{{ID: "parent", Include: true}, {ID: "child", Include: false}, {ID: "leaf", Include: true}}, Labels: map[string]string{"parent": "手册", "child": "内部目录", "leaf": "公开说明"}}
	text := knowledgeSyncSourceDescription(root)
	if text != "team/handbook；包含：手册；排除：内部目录；包含：公开说明" {
		t.Fatalf("source=%s", text)
	}
	root.Task.Selection = documentsync.Selection{Include: []string{"wiki:source"}, Exclude: []string{"wiki:private"}}
	if text := knowledgeSyncSourceDescription(root); !strings.Contains(text, "包含：wiki:source；排除：wiki:private") {
		t.Fatalf("legacy selection description=%s", text)
	}
	root.Task.SourceType, root.Task.APISourceName = "api", "CRM 知识"
	if text := knowledgeSyncSourceDescription(root); text != "CRM 知识" {
		t.Fatalf("API source=%s", text)
	}
}

type knowledgeSyncQueryRepository struct {
	documentsync.TaskRepository
	roots                          []documentsync.SourceRoot
	documents                      []documentsync.SourceDocument
	runs                           []documentsync.SyncRun
	limits                         []int
	documentsErr, runsErr, rootErr error
}

func (r *knowledgeSyncQueryRepository) ListRoots(context.Context) ([]documentsync.SourceRoot, error) {
	return r.roots, r.rootErr
}
func (r *knowledgeSyncQueryRepository) GetRoot(_ context.Context, id string) (documentsync.SourceRoot, error) {
	if r.rootErr != nil {
		return documentsync.SourceRoot{}, r.rootErr
	}
	for _, root := range r.roots {
		if root.ID == id {
			return root, nil
		}
	}
	return documentsync.SourceRoot{}, documentsync.ErrNotFound
}
func (r *knowledgeSyncQueryRepository) ListDocuments(context.Context, string) ([]documentsync.SourceDocument, error) {
	return r.documents, r.documentsErr
}
func (r *knowledgeSyncQueryRepository) ListRecentRuns(_ context.Context, _ string, limit int) ([]documentsync.SyncRun, error) {
	r.limits = append(r.limits, limit)
	runs := slices.Clone(r.runs)
	sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt.After(runs[j].StartedAt) })
	if len(runs) > limit {
		runs = runs[:limit]
	}
	return runs, r.runsErr
}

type knowledgeSyncQueryIdentity struct {
	principals map[string]iam.Principal
	resolved   []string
}

func (i *knowledgeSyncQueryIdentity) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	i.resolved = append(i.resolved, id)
	value, ok := i.principals[id]
	if !ok {
		return iam.Principal{}, documentsync.ErrAuthorization
	}
	return value, nil
}
func (*knowledgeSyncQueryIdentity) ListWorkspaces(context.Context, iam.Principal) ([]iam.Workspace, error) {
	return []iam.Workspace{{ID: "ws", OrganizationID: "org", Status: "active"}}, nil
}

type knowledgeSyncQueryConnections struct{ users []string }

func (c *knowledgeSyncQueryConnections) ListConnections(_ context.Context, principal enterpriseconnector.Principal, _ string) ([]enterpriseconnector.ContentConnection, error) {
	c.users = append(c.users, principal.SubjectID)
	return []enterpriseconnector.ContentConnection{{ID: "auth-" + principal.SubjectID, Provider: "feishu", OwnerUserID: principal.SubjectID, WorkspaceID: "ws", OrganizationID: "org", Status: enterpriseconnector.ConnectionActive}}, nil
}

type knowledgeSyncQueryTree struct{ SyncTree }

func (knowledgeSyncQueryTree) ValidateRoot(context.Context, documentsync.SourceRoot, string) error {
	return nil
}

func knowledgeSyncQueryFixture(t *testing.T) (*SyncService, *knowledgeSyncQueryRepository, *knowledgeSyncQueryIdentity, *knowledgeSyncQueryConnections, iam.Principal) {
	t.Helper()
	viewer := iam.Principal{SubjectID: "viewer", Memberships: []iam.Membership{{WorkspaceID: "ws", OrganizationID: "org", Role: iam.WorkspaceMember}}}
	owner := iam.Principal{SubjectID: "owner", Memberships: []iam.Membership{{WorkspaceID: "ws", OrganizationID: "org", Role: iam.WorkspaceAdmin}}}
	identity := &knowledgeSyncQueryIdentity{principals: map[string]iam.Principal{"viewer": viewer, "owner": owner}}
	repository := &knowledgeSyncQueryRepository{TaskRepository: knowledgesynctest.NewMemoryRepository(), roots: []documentsync.SourceRoot{knowledgeSyncQueryRoot()}}
	if _, err := repository.SaveCapability(t.Context(), documentsync.Capability{ConnectorID: "enterprise:org:feishu", DocumentSyncEnabled: true}, 0); err != nil {
		t.Fatal(err)
	}
	connections := &knowledgeSyncQueryConnections{}
	service := &SyncService{repository: repository, identities: identity, connections: connections, tree: knowledgeSyncQueryTree{}, providerStatuses: func(context.Context, string) ([]enterpriseconnector.ProviderStatus, error) {
		return []enterpriseconnector.ProviderStatus{{ID: "feishu", ContentGrantEnabled: true}}, nil
	}}
	return service, repository, identity, connections, viewer
}

func TestKnowledgeSyncGetUsesTaskOwnerAuthorizationAndCurrentRevision(t *testing.T) {
	t.Parallel()
	service, repository, identity, connections, viewer := knowledgeSyncQueryFixture(t)
	repository.roots[0].Task.Selection.Exclude = nil
	task, err := service.Get(t.Context(), viewer, "ws", "task")
	if task.Selection.Exclude == nil {
		t.Fatal("selection exclusions must be an array")
	}
	if err != nil || task.CanManage || task.AuthorizationID != "auth-owner" || task.Revision != 7 || task.Phase != "waiting" {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	if !slices.Contains(identity.resolved, "owner") || !slices.Contains(connections.users, "owner") || slices.Contains(connections.users, "viewer") || !slices.Equal(repository.limits, []int{1}) {
		t.Fatalf("identities=%v connections=%v limits=%v", identity.resolved, connections.users, repository.limits)
	}
}

func TestKnowledgeSyncQueriesHideDeletedOtherWorkspaceAndLegacyRoots(t *testing.T) {
	t.Parallel()
	service, repository, _, _, viewer := knowledgeSyncQueryFixture(t)
	valid := knowledgeSyncQueryRoot()
	valid.Task.MigrationRequired = true
	deleted := knowledgeSyncQueryRoot()
	deleted.ID = "deleted"
	deleted.Task.Deleted = true
	other := knowledgeSyncQueryRoot()
	other.ID, other.WorkspaceID = "other", "another"
	legacy := knowledgeSyncQueryRoot()
	legacy.ID, legacy.Task = "legacy", nil
	repository.roots = []documentsync.SourceRoot{valid, deleted, other, legacy}
	tasks, err := service.List(t.Context(), viewer, "ws")
	if err != nil || len(tasks) != 1 || tasks[0].ID != "task" || tasks[0].Phase != "blocked" {
		t.Fatalf("tasks=%+v err=%v", tasks, err)
	}
	for _, id := range []string{"deleted", "other", "legacy", "missing"} {
		if _, err := service.Get(t.Context(), viewer, "ws", id); !errors.Is(err, documentsync.ErrNotFound) {
			t.Fatalf("Get(%s) err=%v", id, err)
		}
	}
	if _, _, err := service.getRoot(t.Context(), viewer, "ws", "task", true); !errors.Is(err, documentsync.ErrAuthorization) {
		t.Fatalf("member manage err=%v", err)
	}
}

func TestKnowledgeSyncQueriesIgnorePreviousGenerationWithoutRemovingHistory(t *testing.T) {
	t.Parallel()
	service, repository, _, _, viewer := knowledgeSyncQueryFixture(t)
	now := time.Now().UTC()
	repository.roots[0].Task.ExecutionAfter = now
	repository.roots[0].LastSuccessAt = &now
	repository.runs = []documentsync.SyncRun{{ID: "old", Status: documentsync.RunFailed, StartedAt: now.Add(-time.Second), Items: []documentsync.SyncItem{{ExternalDocumentID: "old-failure", Status: documentsync.ItemFailed}}}}
	task, err := service.Get(t.Context(), viewer, "ws", "task")
	if err != nil || task.Phase != "waiting" || task.Failed != 0 || task.LastSuccessAt == nil || !task.LastSuccessAt.Equal(now) {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	runs, err := service.Runs(t.Context(), viewer, "ws", "task")
	if err != nil || len(runs) != 1 || runs[0].ID != "old" || !slices.Equal(repository.limits, []int{1, 50}) {
		t.Fatalf("runs=%+v limits=%v err=%v", runs, repository.limits, err)
	}
}

func TestKnowledgeSyncQueriesPropagateRepositoryFailuresAndReturnEmptyArrays(t *testing.T) {
	t.Parallel()
	service, repository, _, _, viewer := knowledgeSyncQueryFixture(t)
	failure := errors.New("database unavailable")
	repository.documentsErr = failure
	if _, err := service.Get(t.Context(), viewer, "ws", "task"); !errors.Is(err, failure) {
		t.Fatalf("document error=%v", err)
	}
	repository.documentsErr, repository.runsErr = nil, failure
	if _, err := service.Get(t.Context(), viewer, "ws", "task"); !errors.Is(err, failure) {
		t.Fatalf("run projection error=%v", err)
	}
	if _, err := service.Runs(t.Context(), viewer, "ws", "task"); !errors.Is(err, failure) {
		t.Fatalf("runs error=%v", err)
	}
	repository.runsErr, repository.roots = nil, nil
	if tasks, err := service.List(t.Context(), viewer, "ws"); err != nil || tasks == nil || len(tasks) != 0 {
		t.Fatalf("empty list=%v err=%v", tasks, err)
	}
}

func TestKnowledgeSyncQueriesAcceptRunAtExecutionBoundaryAndBoundOrderedHistory(t *testing.T) {
	t.Parallel()
	service, repository, _, _, viewer := knowledgeSyncQueryFixture(t)
	now := time.Now().UTC()
	repository.roots[0].Task.ExecutionAfter = now
	repository.runs = []documentsync.SyncRun{{ID: "current", StartedAt: now, Status: documentsync.RunFailed, Items: []documentsync.SyncItem{{ExternalDocumentID: "current-failure", Status: documentsync.ItemFailed}}}}
	task, err := service.Get(t.Context(), viewer, "ws", "task")
	if err != nil || task.Phase != "failed" || task.Failed != 1 {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	for index := range 60 {
		repository.runs = append(repository.runs, documentsync.SyncRun{StartedAt: now.Add(-time.Duration(index+1) * time.Minute)})
	}
	runs, err := service.Runs(t.Context(), viewer, "ws", "task")
	if err != nil || len(runs) != 50 || runs[0].ID != "current" || runs[len(runs)-1].StartedAt.After(runs[0].StartedAt) || !slices.Equal(repository.limits, []int{1, 50}) {
		t.Fatalf("history length=%d limits=%v err=%v", len(runs), repository.limits, err)
	}
}

func TestKnowledgeSyncQueriesProjectConfigurationChangesAsResumablePause(t *testing.T) {
	t.Parallel()
	service, repository, _, _, viewer := knowledgeSyncQueryFixture(t)
	repository.roots[0].Task.ConnectorRevision = 1
	service.providerRevision = func(context.Context, string, string) (uint64, error) { return 2, nil }
	task, err := service.Get(t.Context(), viewer, "ws", "task")
	if err != nil || task.Phase != "paused" || !task.Paused || task.BlockedReason != "Connector 配置已更新，请确认后恢复同步。" {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	if repository.roots[0].Paused {
		t.Fatal("a read must not write the root pause state")
	}
	if task.Revision != repository.roots[0].Revision {
		t.Fatal("projection must preserve the persisted CAS revision")
	}
	if _, err := repository.SaveCapability(t.Context(), documentsync.Capability{ConnectorID: "enterprise:org:feishu", DocumentSyncEnabled: false}, 1); err != nil {
		t.Fatal(err)
	}
	task, err = service.Get(t.Context(), viewer, "ws", "task")
	if err != nil || task.Phase != "blocked" {
		t.Fatalf("disabled source task=%+v err=%v", task, err)
	}
}
