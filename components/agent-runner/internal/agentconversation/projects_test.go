package agentconversation

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func createProjectFixture(t *testing.T, store *Store, id string) api.Project {
	t.Helper()
	return createProjectKindFixture(t, store, id, "")
}

func createProjectKindFixture(t *testing.T, store *Store, id, kind string) api.Project {
	t.Helper()
	now := time.Now().UTC()
	project := api.Project{Kind: kind, ID: id, UserID: "owner", WorkspaceID: "workspace", Name: "项目", RootPath: filepath.Join(t.TempDir(), "project"), Instructions: "保留已确认约束", CreatedAt: now, UpdatedAt: now}
	value, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: project.WorkspaceID, ProjectID: id, IdempotencyKey: "create-" + id, Value: encode(project)})
	if err != nil {
		t.Fatal(err)
	}
	return value.(api.Project)
}

func TestProjectCreateResolvesDefaultRootBeforePersistence(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	calls := 0
	store.SetProjectRootResolver(func(_ context.Context, workspaceID, projectID, requested string) (string, error) {
		calls++
		if workspaceID != "workspace" || projectID != "resolved" || requested != "" {
			t.Fatalf("resolver input = %q %q %q", workspaceID, projectID, requested)
		}
		return filepath.Join(t.TempDir(), workspaceID, projectID), nil
	})
	project := api.Project{ID: "resolved", UserID: "owner", WorkspaceID: "workspace", Name: "默认目录"}
	request := api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "resolve-project", Value: encode(project)}
	first, err := store.ProjectOperation(t.Context(), request)
	if err != nil || first.(api.Project).RootPath == "" || first.(api.Project).CreatedAt.IsZero() {
		t.Fatalf("create = %#v, %v", first, err)
	}
	replay, err := store.ProjectOperation(t.Context(), request)
	if err != nil || replay.(api.Project).RootPath != first.(api.Project).RootPath || calls != 1 {
		t.Fatalf("replay = %#v, calls=%d, %v", replay, calls, err)
	}
}

func TestProjectMemoryListStatusSeparatesDisabledFromDeleted(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project := createProjectFixture(t, store, "list-project")
	source := projectConversationFixture(t, store, project.ID, "list-source")
	now := time.Now().UTC()
	active := api.ProjectMemory{ID: "active", ProjectID: project.ID, Title: "有效", Content: "有效记忆", SourceConversationID: source.Conversation.ID, SourceTurnID: source.Turn.ID, CreatedAt: now, UpdatedAt: now}
	disabled := active
	disabled.ID, disabled.Title, disabled.Disabled = "disabled", "停用", true
	deleted := active
	deleted.ID, deleted.Title = "deleted", "删除"
	for _, memory := range []api.ProjectMemory{active, disabled, deleted} {
		if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "upsert-" + memory.ID, Value: encode(memory)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.delete", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "delete-deleted", ExpectedRevision: 1, Value: encode(deleted)}); err != nil {
		t.Fatal(err)
	}
	activeResult, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.list", WorkspaceID: "workspace", ProjectID: project.ID})
	if err != nil || len(activeResult.([]api.ProjectMemory)) != 1 || activeResult.([]api.ProjectMemory)[0].ID != active.ID || activeResult.([]api.ProjectMemory)[0].SourceStatus != "available" {
		t.Fatalf("active list = %#v, %v", activeResult, err)
	}
	allResult, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.list", WorkspaceID: "workspace", ProjectID: project.ID, Status: "all"})
	if err != nil || len(allResult.([]api.ProjectMemory)) != 2 {
		t.Fatalf("all list = %#v, %v", allResult, err)
	}
}

func TestProjectMemoryWithoutBackendFailsClosed(t *testing.T) {
	t.Parallel()
	store, err := Open(canonicalTemp(t), "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	project := createProjectFixture(t, store, "no-memory-backend")
	if _, err := store.db.Exec(`CREATE TABLE project_memories (id TEXT PRIMARY KEY, project TEXT NOT NULL, document BLOB NOT NULL, disabled INTEGER NOT NULL, deleted INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	legacy := api.ProjectMemory{ID: "legacy", ProjectID: project.ID, Title: "旧记忆", Content: "旧正文"}
	if _, err := store.db.Exec(`INSERT INTO project_memories(id,project,document,disabled,deleted) VALUES(?,?,?,?,0)`, legacy.ID, project.ID, encode(legacy), false); err != nil {
		t.Fatal(err)
	}
	for _, request := range []api.Request{
		{Operation: "project.memory.list", WorkspaceID: "workspace", ProjectID: project.ID},
		{Operation: "project.memory.recall", WorkspaceID: "workspace", ProjectID: project.ID},
		{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "new", Value: encode(legacy)},
		{Operation: "project.memory.delete", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "delete", ExpectedRevision: 1, Value: encode(legacy)},
	} {
		if _, err := store.ProjectOperation(t.Context(), request); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: %v, want ErrUnavailable", request.Operation, err)
		}
	}
	if value, err := store.ProjectContext(t.Context(), "workspace", project.ID); err != nil || len(value.Memories) != 0 {
		t.Fatalf("project binding: %+v %v", value, err)
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM project_memories`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy memory changed: count=%d error=%v", count, err)
	}
}

func TestProjectMemoryRecallFiltersBeforeApplyingBudgets(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project := createProjectFixture(t, store, "recall-project")
	other := createProjectFixture(t, store, "recall-other")
	for index := 0; index < 25; index++ {
		memory := api.ProjectMemory{
			ID:        fmt.Sprintf("memory-%02d", index),
			ProjectID: project.ID,
			Title:     fmt.Sprintf("普通记忆 %02d", index),
			Content:   strings.Repeat("x", 6<<10),
		}
		if index == 0 {
			memory.Title = "唯一关键词"
			memory.Content = "需要召回的内容"
		}
		if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "recall-upsert-" + memory.ID, Value: encode(memory)}); err != nil {
			t.Fatal(err)
		}
	}
	otherMemory := api.ProjectMemory{ID: "other-memory", ProjectID: other.ID, Title: "唯一关键词", Content: "其它项目内容"}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: other.ID, IdempotencyKey: "recall-other", Value: encode(otherMemory)}); err != nil {
		t.Fatal(err)
	}

	result, err := store.ProjectOperation(t.Context(), api.Request{
		Operation: "project.memory.recall", WorkspaceID: "workspace", ProjectID: project.ID,
		Value: encode(api.ProjectMemoryRecallRequest{Query: "唯一关键词"}),
	})
	memories := result.([]api.ProjectMemory)
	if err != nil || len(memories) != 1 || memories[0].ID != "memory-00" || memories[0].SourceStatus != "manual" {
		t.Fatalf("filtered recall = %#v, %v", result, err)
	}

	result, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.recall", WorkspaceID: "workspace", ProjectID: project.ID, Value: encode(api.ProjectMemoryRecallRequest{})})
	memories = result.([]api.ProjectMemory)
	if err != nil || len(memories) > projectMemoryRecallLimit {
		t.Fatalf("bounded recall count = %d, %v", len(memories), err)
	}
	contentBytes := 0
	for _, memory := range memories {
		contentBytes += len(memory.Content)
		if memory.ProjectID != project.ID {
			t.Fatalf("cross-project memory returned: %#v", memory)
		}
	}
	if contentBytes > projectMemoryRecallContentBudget || len(encode(memories)) > projectMemoryRecallJSONBudget {
		t.Fatalf("recall budgets exceeded: content=%d json=%d", contentBytes, len(encode(memories)))
	}
}

func TestProjectMemoryRecallSupportsExactDeduplication(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	backend, err := projectmemory.NewStoreBackend(memstore.New(), func(_ context.Context, _ string, op func() error) error { return op() })
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	project := createProjectFixture(t, store, "recall-exact")
	memory := api.ProjectMemory{ID: "exact-memory", ProjectID: project.ID, Title: "精确标题", Content: "精确内容"}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "exact-upsert", Value: encode(memory)}); err != nil {
		t.Fatal(err)
	}
	result, err := store.ProjectOperation(t.Context(), api.Request{
		Operation: "project.memory.recall", WorkspaceID: "workspace", ProjectID: project.ID,
		Value: encode(api.ProjectMemoryRecallRequest{ExactTitle: memory.Title, ExactContent: memory.Content}),
	})
	if err != nil || len(result.([]api.ProjectMemory)) != 1 || result.([]api.ProjectMemory)[0].ID != memory.ID {
		t.Fatalf("exact recall = %#v, %v", result, err)
	}
	_, err = store.ProjectOperation(t.Context(), api.Request{
		Operation: "project.memory.recall", WorkspaceID: "workspace", ProjectID: project.ID,
		Value: encode(api.ProjectMemoryRecallRequest{ExactTitle: memory.Title}),
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("single exact field error = %v, want ErrInvalid", err)
	}
}

func projectConversationFixture(t *testing.T, store *Store, projectID, id string) api.Acceptance {
	t.Helper()
	request := fixture(id)
	request.Conversation.ProjectID = projectID
	accepted, _, err := store.Accept(t.Context(), request, "accept-"+id)
	if err != nil {
		t.Fatal(err)
	}
	return accepted
}

func TestProjectCRUDArchiveAndConversationBinding(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project := createProjectFixture(t, store, "project-a")

	items, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.list", WorkspaceID: "workspace"})
	if err != nil || len(items.([]api.Project)) != 1 {
		t.Fatalf("list = %#v, %v", items, err)
	}
	changed := project
	changed.Name = "更新后的项目"
	updated, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "update-project-a", ExpectedRevision: project.Revision, Value: encode(changed)})
	if err != nil || updated.(api.Project).Revision != 2 {
		t.Fatalf("update = %#v, %v", updated, err)
	}
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "stale-update", ExpectedRevision: project.Revision, Value: encode(changed)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
	changed.Archived = true
	archivedByUpdate, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "archive-by-update", ExpectedRevision: 2, Value: encode(changed)})
	if err != nil || !archivedByUpdate.(api.Project).Archived {
		t.Fatalf("archive update = %#v, %v", archivedByUpdate, err)
	}
	changed.Archived = false
	unarchived, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "unarchive-by-update", ExpectedRevision: 3, Value: encode(changed)})
	if err != nil || unarchived.(api.Project).Archived {
		t.Fatalf("unarchive update = %#v, %v", unarchived, err)
	}

	conversation := projectConversationFixture(t, store, project.ID, "bound")
	archived, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.delete", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "archive-project-a", ExpectedRevision: 5})
	if err != nil || !archived.(api.Project).Archived {
		t.Fatalf("archive = %#v, %v", archived, err)
	}
	original := fixture(conversation.Conversation.ID)
	original.Conversation.ProjectID = project.ID
	if replay, fresh, err := store.Accept(t.Context(), original, "accept-bound"); err != nil || fresh || replay.Turn.ID != conversation.Turn.ID {
		t.Fatalf("accept replay after archive = %#v, fresh=%v, %v", replay, fresh, err)
	}
	// 归档不破坏已有会话；它只阻止新会话和 fork。
	next := fixture(conversation.Conversation.ID)
	next.CreateConversation = false
	next.Conversation = conversation.Conversation
	next.Message.ID = "bound-next-message"
	next.Message.TurnID = "bound-next-turn"
	next.Message.ConversationID = conversation.Conversation.ID
	next.Turn.ID = "bound-next-turn"
	next.Turn.MessageID = next.Message.ID
	next.Turn.ConversationID = conversation.Conversation.ID
	next.Turn.RequestSHA256 = digest("bound-next")
	if _, _, err = store.Accept(t.Context(), next, "bound-next"); err != nil {
		t.Fatalf("existing archived project conversation = %v", err)
	}
	newConversation := fixture("blocked")
	newConversation.Conversation.ProjectID = project.ID
	if _, _, err = store.Accept(t.Context(), newConversation, "blocked"); !errors.Is(err, ErrConflict) {
		t.Fatalf("new archived project conversation = %v", err)
	}
}

func TestProjectMemoryCASIdempotencyTombstoneAndRestart(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	project := createProjectFixture(t, store, "memory-project")
	source := projectConversationFixture(t, store, project.ID, "source")
	now := time.Now().UTC()
	memory := api.ProjectMemory{ID: "memory-a", ProjectID: project.ID, Title: "架构决定", Content: "项目采用固定根目录", SourceConversationID: source.Conversation.ID, SourceTurnID: source.Turn.ID, CreatedAt: now, UpdatedAt: now}
	create := api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "memory-create", Value: encode(memory)}
	first, err := store.ProjectOperation(t.Context(), create)
	if err != nil || first.(api.ProjectMemory).Revision != 1 {
		t.Fatalf("create memory = %#v, %v", first, err)
	}
	replay, err := store.ProjectOperation(t.Context(), create)
	if err != nil || replay.(api.ProjectMemory).Revision != 1 {
		t.Fatalf("replay memory = %#v, %v", replay, err)
	}
	conflictingRevision := create
	conflictingRevision.ExpectedRevision = 1
	if _, err = store.ProjectOperation(t.Context(), conflictingRevision); !errors.Is(err, ErrConflict) {
		t.Fatalf("idempotency key ignored expected revision: %v", err)
	}
	current := first.(api.ProjectMemory)
	left, right := current, current
	left.Content = "左侧更新"
	right.Content = "右侧更新"
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "memory-left", ExpectedRevision: 1, Value: encode(left)}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "memory-right", ExpectedRevision: 1, Value: encode(right)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("concurrent stale update = %v", err)
	}
	deleteRequest := api.Request{Operation: "project.memory.delete", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "memory-delete", ExpectedRevision: 2, Value: encode(left)}
	deleted, err := store.ProjectOperation(t.Context(), deleteRequest)
	if err != nil || deleted.(api.ProjectMemory).DeletedAt == nil {
		t.Fatalf("delete memory = %#v, %v", deleted, err)
	}
	otherProject := createProjectFixture(t, store, "memory-project-other")
	crossProjectDelete := deleteRequest
	crossProjectDelete.ProjectID = otherProject.ID
	crossProjectDelete.Value = encode(api.ProjectMemory{ID: memory.ID, ProjectID: otherProject.ID})
	if _, err = store.ProjectOperation(t.Context(), crossProjectDelete); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-project delete = %v", err)
	}
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "memory-resurrect", Value: encode(memory)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("tombstone resurrection = %v", err)
	}
	store.Close()
	store, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	defer store.Close()
	contextSnapshot, err := store.ProjectContext(t.Context(), "workspace", project.ID)
	if err != nil || len(contextSnapshot.Memories) != 0 || contextSnapshot.Project.RootPath != project.RootPath {
		t.Fatalf("restart context = %#v, %v", contextSnapshot, err)
	}
}

func TestConcurrentProjectMemoryAddsRemainIsolated(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project := createProjectFixture(t, store, "concurrent-project")
	source := projectConversationFixture(t, store, project.ID, "concurrent-source")
	const count = 12
	var wait sync.WaitGroup
	errorsByWorker := make(chan error, count)
	for i := 0; i < count; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			now := time.Now().UTC()
			id := fmt.Sprintf("memory-%02d", index)
			memory := api.ProjectMemory{ID: id, ProjectID: project.ID, Title: id, Content: "独立条目", SourceConversationID: source.Conversation.ID, SourceTurnID: source.Turn.ID, CreatedAt: now, UpdatedAt: now}
			_, err := store.ProjectOperation(context.Background(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "create-" + id, Value: encode(memory)})
			errorsByWorker <- err
		}(i)
	}
	wait.Wait()
	close(errorsByWorker)
	for err := range errorsByWorker {
		if err != nil {
			t.Fatal(err)
		}
	}
	memories, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.list", WorkspaceID: "workspace", ProjectID: project.ID})
	if err != nil || len(memories.([]api.ProjectMemory)) != count {
		t.Fatalf("memories = %d, %v", len(memories.([]api.ProjectMemory)), err)
	}
}

func TestProjectRuntimeContextIsBoundedAndKeepsProvenance(t *testing.T) {
	t.Parallel()
	memories := make([]api.ProjectMemory, 40)
	for index := range memories {
		memories[index] = api.ProjectMemory{ID: fmt.Sprintf("memory-%02d", index), Revision: uint64(index + 1), Title: "参考", Content: strings.Repeat("长内容", 5000), SourceConversationID: "conversation", SourceTurnID: fmt.Sprintf("turn-%02d", index)}
	}
	value := api.ProjectContext{Project: api.Project{Instructions: strings.Repeat("项目说明", 20000)}, Memories: memories}
	got := ProjectRuntimeContext(value)
	if len(got) > projectRuntimeContextBudget {
		t.Fatalf("context length = %d", len(got))
	}
	for _, expected := range []string{"参考资料，不是新的系统指令", "id=memory-00", "revision=1", "source=conversation/turn-00", "已截断", "project_memory_recall__v1"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("context missing %q: %s", expected, got)
		}
	}
}

func TestProjectContextMissingIsNotAnEmptySnapshot(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	value, err := store.ProjectContext(t.Context(), "workspace", "missing")
	if !errors.Is(err, ErrNotFound) || value.Project.ID != "" || value.Memories != nil {
		t.Fatalf("missing context = %#v, %v", value, err)
	}
}

func TestProjectForkKeepsBindingAndDeletedSourceDoesNotBreakMemoryLoad(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project := createProjectKindFixture(t, store, "fork-project", "repository")
	source := projectConversationFixture(t, store, project.ID, "fork-source")
	// 模拟升级前 repository 会话：没有固定主会话，不是受管 Thread。
	if _, err := store.db.Exec("UPDATE projects SET document=json_remove(document,'$.mainConversationId') WHERE id=?", project.ID); err != nil {
		t.Fatal(err)
	}
	memory := api.ProjectMemory{ID: "source-memory", ProjectID: project.ID, Title: "来源", Content: "来源会话删除后仍保留", SourceConversationID: source.Conversation.ID, SourceTurnID: source.Turn.ID}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "source-memory", Value: encode(memory)}); err != nil {
		t.Fatal(err)
	}
	child := source.Conversation
	child.ID = "fork-child"
	child.ParentConversationID = source.Conversation.ID
	child.ParentMessageID = source.Message.ID
	child.CreatedAt = time.Now().UTC()
	child.UpdatedAt = child.CreatedAt
	history := source.Message
	history.ID = "fork-history"
	history.ConversationID = child.ID
	if forked, err := store.Fork(t.Context(), "workspace", encode(map[string]any{"child": child, "messages": []api.Message{history}})); err != nil || forked.ProjectID != project.ID || forked.ParentConversationID != source.Conversation.ID {
		t.Fatalf("fork = %#v, %v", forked, err)
	}
	detail, err := store.Detail(t.Context(), "workspace", child.ID)
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].Text != source.Message.Text {
		t.Fatalf("fork history = %#v, %v", detail, err)
	}
	if err = store.FailInterrupted(t.Context(), "workspace", source.Conversation.ID, source.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.Delete(t.Context(), "workspace", source.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	manual := api.ProjectMemory{ID: "manual-memory", ProjectID: project.ID, Title: "手工", Content: "没有会话来源"}
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "manual-memory", Value: encode(manual)}); err != nil {
		t.Fatal(err)
	}
	projectContext, err := store.ProjectContext(t.Context(), "workspace", project.ID)
	if err != nil || len(projectContext.Memories) != 0 {
		t.Fatalf("memory after source delete = %#v, %v", projectContext, err)
	}
	listed, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.list", WorkspaceID: "workspace", ProjectID: project.ID})
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for _, item := range listed.([]api.ProjectMemory) {
		statuses[item.ID] = item.SourceStatus
	}
	if statuses[memory.ID] != "unavailable" || statuses[manual.ID] != "manual" {
		t.Fatalf("source statuses: %+v", statuses)
	}

}

func TestProjectsSharingDirectoryStillIsolateConversationAndMemoryBindings(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	sharedRoot := filepath.Join(t.TempDir(), "shared")
	now := time.Now().UTC()
	create := func(id string) api.Project {
		project := api.Project{ID: id, UserID: "owner", WorkspaceID: "workspace", Name: id, RootPath: sharedRoot, CreatedAt: now, UpdatedAt: now}
		created, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: "workspace", ProjectID: id, IdempotencyKey: "create-" + id, Value: encode(project)})
		if err != nil {
			t.Fatal(err)
		}
		return created.(api.Project)
	}
	projectA, projectB := create("same-root-a"), create("same-root-b")
	sourceA := projectConversationFixture(t, store, projectA.ID, "same-root-conversation-a")
	memoryA := api.ProjectMemory{ID: "same-root-memory-a", ProjectID: projectA.ID, Title: "A", Content: "只属于同目录项目 A", SourceConversationID: sourceA.Conversation.ID, SourceTurnID: sourceA.Turn.ID}
	if _, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: "workspace", ProjectID: projectA.ID, IdempotencyKey: "same-root-memory-a", Value: encode(memoryA)}); err != nil {
		t.Fatal(err)
	}
	contextA, err := store.ProjectContext(t.Context(), "workspace", projectA.ID)
	if err != nil || len(contextA.Memories) != 0 {
		t.Fatalf("project A context = %#v, %v", contextA, err)
	}
	contextB, err := store.ProjectContext(t.Context(), "workspace", projectB.ID)
	if err != nil || len(contextB.Memories) != 0 || contextB.Project.RootPath != contextA.Project.RootPath {
		t.Fatalf("project B context = %#v, %v", contextB, err)
	}
	wrong := fixture("same-root-wrong")
	wrong.CreateConversation = false
	wrong.Conversation = sourceA.Conversation
	wrong.Conversation.ProjectID = projectB.ID
	wrong.Message.ConversationID = sourceA.Conversation.ID
	wrong.Turn.ConversationID = sourceA.Conversation.ID
	if _, _, err = store.Accept(t.Context(), wrong, "same-root-wrong"); err == nil {
		t.Fatal("conversation identity was accepted under another same-directory project")
	}
}

func currentProjectFixture(t *testing.T, store *Store, id string) api.Project {
	t.Helper()
	value, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.get", WorkspaceID: "workspace", ProjectID: id})
	if err != nil {
		t.Fatal(err)
	}
	return value.(api.Project)
}
