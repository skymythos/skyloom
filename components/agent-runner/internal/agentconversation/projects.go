package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

const (
	projectMemoryRecallLimit         = 20
	projectMemoryRecallContentBudget = 24 << 10
	projectMemoryRecallJSONBudget    = 128 << 10
)

// ProjectRootResolver 在项目落库前准备并返回执行环境内的规范目录。
// requested 为空表示创建默认目录，非空表示绑定已有目录；实现必须幂等并拒绝越界或符号链接路径。
type ProjectRootResolver func(ctx context.Context, workspaceID, projectID, requested string) (string, error)

// SetProjectRootResolver 安装项目目录准备边界；应在 Store 对外服务前调用。
func (s *Store) SetProjectRootResolver(resolver ProjectRootResolver) {
	s.projectRootMu.Lock()
	defer s.projectRootMu.Unlock()
	s.projectRoot = resolver
}

// SetProjectMemoryBackend 安装项目记忆权威后端；未安装时项目记忆操作显式失败。
func (s *Store) SetProjectMemoryBackend(backend projectmemory.Backend) {
	s.projectMemoryMu.Lock()
	defer s.projectMemoryMu.Unlock()
	s.projectMemory = backend
}

func (s *Store) projectMemoryBackend() projectmemory.Backend {
	s.projectMemoryMu.RLock()
	defer s.projectMemoryMu.RUnlock()
	return s.projectMemory
}

func (s *Store) resolveProjectRoot(ctx context.Context, workspaceID, projectID, requested string) (string, error) {
	s.projectRootMu.RLock()
	resolver := s.projectRoot
	s.projectRootMu.RUnlock()
	if resolver != nil {
		return resolver(ctx, workspaceID, projectID, requested)
	}
	if !filepath.IsAbs(requested) || filepath.Clean(requested) != requested {
		return "", ErrInvalid
	}
	return requested, nil
}

func (s *Store) project(ctx context.Context, q queryer, workspaceID, projectID string, allowArchived bool) (api.Project, error) {
	p, err := s.projectForRead(ctx, q, workspaceID, projectID, allowArchived)
	if err == nil && p.PurgeState != "" {
		return p, ErrConflict
	}
	return p, err
}

func (s *Store) projectForRead(ctx context.Context, q queryer, workspaceID, projectID string, allowArchived bool) (api.Project, error) {
	if !validID(workspaceID) || !validID(projectID) {
		return api.Project{}, ErrInvalid
	}
	var document []byte
	var archived bool
	err := q.QueryRowContext(ctx, `SELECT document,archived FROM projects WHERE id=? AND workspace=?`, projectID, workspaceID).Scan(&document, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Project{}, ErrNotFound
	}
	if err != nil {
		return api.Project{}, err
	}
	var project api.Project
	if json.Unmarshal(document, &project) != nil {
		return api.Project{}, ErrInvalid
	}
	if project.UserID != s.owner || project.WorkspaceID != workspaceID {
		return api.Project{}, ErrForbidden
	}
	if archived && !allowArchived {
		return project, ErrConflict
	}
	return project, nil
}

func validProject(project api.Project, owner string) bool {
	name := strings.TrimSpace(project.Name)
	instructions := strings.TrimSpace(project.Instructions)
	return validID(project.ID) && validID(project.WorkspaceID) && project.UserID == owner &&
		project.PurgeState == "" && project.PurgeError == "" && name != "" && len([]rune(name)) <= 160 &&
		len(instructions) <= 64<<10 && validProjectKind(project.Kind) && project.MainConversationID == "" && len(project.DetachedRepositories) == 0
}

func validProjectMemory(memory api.ProjectMemory) bool {
	sourceValid := memory.SourceConversationID == "" && memory.SourceTurnID == "" || validID(memory.SourceConversationID) && validID(memory.SourceTurnID)
	return validID(memory.ID) && validID(memory.ProjectID) && sourceValid &&
		strings.TrimSpace(memory.Title) != "" && len([]rune(strings.TrimSpace(memory.Title))) <= 200 &&
		strings.TrimSpace(memory.Content) != "" && len(memory.Content) <= 64<<10
}

func projectCommand(ctx context.Context, tx *sql.Tx, workspaceID, key, operation, fingerprint string) (json.RawMessage, bool, error) {
	if key == "" || len(key) > 200 {
		return nil, false, ErrInvalid
	}
	var purgeCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM project_purges WHERE workspace=? AND key=?`, workspaceID, key).Scan(&purgeCount); err != nil {
		return nil, false, err
	}
	if purgeCount != 0 {
		return nil, false, ErrConflict
	}
	var savedOperation, savedDigest string
	var response []byte
	err := tx.QueryRowContext(ctx, `SELECT operation,digest,response FROM project_commands WHERE workspace=? AND key=?`, workspaceID, key).Scan(&savedOperation, &savedDigest, &response)
	if err == nil {
		if savedOperation != operation || savedDigest != fingerprint {
			return nil, false, ErrConflict
		}
		return response, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	return nil, false, nil
}

func saveProjectCommand(ctx context.Context, tx *sql.Tx, q api.Request, fingerprint string, response any) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO project_commands(workspace,key,operation,digest,response) VALUES(?,?,?,?,?)`, q.WorkspaceID, q.IdempotencyKey, q.Operation, fingerprint, encode(response))
	return err
}

// ProjectOperation 使用 SQLite 管理项目元数据，并经项目记忆后端执行记忆操作。
// 输入 q 的 WorkspaceID/ProjectID 是调用边界，Value 是完整对象；输出是当前权威版本。
func (s *Store) ProjectOperation(ctx context.Context, q api.Request) (any, error) {
	if !validID(q.WorkspaceID) {
		return nil, ErrInvalid
	}
	if q.Operation == "project.purge.prepare" {
		return s.prepareProjectPurge(ctx, q)
	}
	if q.Operation == "project.purge" {
		return s.purgeProject(ctx, q)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	switch q.Operation {
	case "project.list", "project.lookup":
		return s.queryProjects(ctx, tx, q)
	case "project.get":
		return s.projectForRead(ctx, tx, q.WorkspaceID, q.ProjectID, true)
	case "project.repository.associate":
		return s.associateProjectRepository(ctx, tx, q)
	case "project.main.bind":
		return s.bindMainConversation(ctx, tx, q)
	case "project.create":
		return s.createProject(ctx, tx, q)
	case "project.update":
		return s.mutateProjectWithSidecars(ctx, tx, q)
	case "project.delete":
		return s.mutateProjectWithSidecars(ctx, tx, q)
	case "project.memory.page":
		return s.pageProjectMemories(ctx, tx, q)
	case "project.memory.list":
		return s.listProjectMemories(ctx, tx, q.WorkspaceID, q.ProjectID, q.Status == "all")
	case "project.memory.recall":
		return s.recallProjectMemories(ctx, tx, q)
	case "project.memory.upsert":
		return s.upsertProjectMemory(ctx, tx, q)
	case "project.memory.delete":
		return s.deleteProjectMemory(ctx, tx, q)
	default:
		return nil, ErrInvalid
	}
}

func (s *Store) recallProjectMemories(ctx context.Context, tx *sql.Tx, q api.Request) ([]api.ProjectMemory, error) {
	if _, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, true); err != nil {
		return nil, err
	}
	var request api.ProjectMemoryRecallRequest
	if len(q.Value) != 0 && json.Unmarshal(q.Value, &request) != nil {
		return nil, ErrInvalid
	}
	request.Query = strings.TrimSpace(request.Query)
	request.ExactTitle = strings.TrimSpace(request.ExactTitle)
	request.ExactContent = strings.TrimSpace(request.ExactContent)
	if len([]rune(request.Query)) > 500 || len([]rune(request.ExactTitle)) > 200 || len(request.ExactContent) > 64<<10 ||
		(request.ExactTitle == "") != (request.ExactContent == "") {
		return nil, ErrInvalid
	}

	backend := s.projectMemoryBackend()
	if backend == nil {
		return nil, ErrUnavailable
	}
	var items []api.ProjectMemory
	var err error
	if request.Query != "" && request.ExactTitle == "" {
		recaller, ok := backend.(projectmemory.Recaller)
		if !ok {
			return nil, ErrUnavailable
		}
		items, err = recaller.Recall(ctx, projectMemoryScope(s.owner, q.WorkspaceID, q.ProjectID), request.Query, projectMemoryRecallLimit)
	} else {
		items, err = s.exactProjectMemory(ctx, backend, projectMemoryScope(s.owner, q.WorkspaceID, q.ProjectID), request)
	}
	if err != nil {
		return nil, mapProjectMemoryBackendError(err)
	}

	memories := make([]api.ProjectMemory, 0, projectMemoryRecallLimit)
	contentBytes, jsonBytes := 0, 2 // []
	for _, memory := range items {
		if len(memories) >= projectMemoryRecallLimit {
			break
		}
		if request.ExactTitle != "" && (memory.Title != request.ExactTitle || memory.Content != request.ExactContent) {
			continue
		}
		memory.SourceStatus, err = s.projectMemorySourceStatus(ctx, tx, q.WorkspaceID, memory)
		if err != nil {
			return nil, err
		}
		encoded, marshalErr := json.Marshal(memory)
		if marshalErr != nil {
			return nil, marshalErr
		}
		separator := 0
		if len(memories) != 0 {
			separator = 1
		}
		if contentBytes+len(memory.Content) > projectMemoryRecallContentBudget || jsonBytes+separator+len(encoded) > projectMemoryRecallJSONBudget {
			continue
		}
		memories = append(memories, memory)
		contentBytes += len(memory.Content)
		jsonBytes += separator + len(encoded)
	}
	return memories, nil
}

func (s *Store) listProjects(ctx context.Context, tx *sql.Tx, workspaceID string) ([]api.Project, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM projects WHERE workspace=? ORDER BY archived,json_extract(document,'$.updatedAt') DESC,id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []api.Project{}
	for rows.Next() {
		var document []byte
		var project api.Project
		if err = rows.Scan(&document); err != nil || json.Unmarshal(document, &project) != nil {
			return nil, ErrInvalid
		}
		if project.UserID != s.owner {
			return nil, ErrForbidden
		}
		projects = append(projects, project)
	}
	return projects, rows.Err()
}

func (s *Store) createProject(ctx context.Context, tx *sql.Tx, q api.Request) (api.Project, error) {
	var project api.Project
	if json.Unmarshal(q.Value, &project) != nil || project.ID != q.ProjectID || project.WorkspaceID != q.WorkspaceID || project.Archived || project.Revision > 1 || !validProject(project, s.owner) || !validRepositoryBindings(project.Repositories) || !validLocalDirectoryBindings(project.LocalDirectories) {
		return project, ErrInvalid
	}
	project.Name = strings.TrimSpace(project.Name)
	project.Instructions = strings.TrimSpace(project.Instructions)
	if err := s.purgeRecreationAllowed(ctx, tx, project.ID); err != nil {
		return project, err
	}
	fingerprint := digest(q.Value)
	response, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, fingerprint)
	if errors.Is(err, ErrConflict) {
		var legacy api.Project
		_ = json.Unmarshal(q.Value, &legacy)
		for i := range legacy.Repositories {
			legacy.Repositories[i].Directory = strings.SplitN(legacy.Repositories[i].Directory, "/", 2)[0]
		}
		if value, marshalErr := json.Marshal(legacy); marshalErr == nil {
			response, replay, err = projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, digest(json.RawMessage(value)))
		}
	}
	if err != nil {
		return project, err
	} else if replay {
		if json.Unmarshal(response, &project) != nil {
			return project, ErrInvalid
		}
		return project, nil
	}
	resolvedRoot, err := s.resolveProjectRoot(ctx, project.WorkspaceID, project.ID, project.RootPath)
	project.RootPath = resolvedRoot
	if err != nil || !filepath.IsAbs(project.RootPath) || filepath.Clean(project.RootPath) != project.RootPath {
		return project, ErrInvalid
	}
	if err = s.purgeRootAvailable(ctx, tx, project.RootPath); err != nil {
		return project, err
	}
	now := time.Now().UTC()
	project.Revision = 1
	project.CreatedAt = now
	project.UpdatedAt = now
	if _, err := tx.ExecContext(ctx, `INSERT INTO projects(id,workspace,document,archived) VALUES(?,?,?,0)`, project.ID, project.WorkspaceID, encode(project)); err != nil {
		return project, ErrConflict
	}
	if err := saveProjectCommand(ctx, tx, q, fingerprint, project); err != nil {
		return project, err
	}
	return project, tx.Commit()
}

func (s *Store) updateProject(ctx context.Context, tx *sql.Tx, q api.Request) (api.Project, error) {
	var update api.Project
	if json.Unmarshal(q.Value, &update) != nil || update.ID != q.ProjectID || update.WorkspaceID != q.WorkspaceID || update.UserID != s.owner || strings.TrimSpace(update.Name) == "" || len([]rune(strings.TrimSpace(update.Name))) > 160 || len(strings.TrimSpace(update.Instructions)) > 64<<10 || q.ExpectedRevision == 0 {
		return update, ErrInvalid
	}
	hasLocalDirs, err := jsonHasField(q.Value, "localDirectories")
	if err != nil {
		return update, ErrInvalid
	}
	if hasLocalDirs && !validLocalDirectoryBindings(update.LocalDirectories) {
		return update, ErrInvalid
	}
	fingerprint := digest(struct {
		Value    json.RawMessage
		Revision uint64
	}{q.Value, q.ExpectedRevision})
	if response, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, fingerprint); err != nil {
		return update, err
	} else if replay {
		if json.Unmarshal(response, &update) != nil {
			return update, ErrInvalid
		}
		return update, nil
	}
	current, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, true)
	if err != nil {
		return update, err
	}
	if current.Revision != q.ExpectedRevision || update.Kind != "" && update.Kind != current.Kind || update.MainConversationID != "" && update.MainConversationID != current.MainConversationID {
		return current, ErrConflict
	}
	update.PurgeState = current.PurgeState
	update.PurgeError = current.PurgeError
	update.Repositories = current.Repositories
	if !hasLocalDirs {
		update.LocalDirectories = current.LocalDirectories
	} else if len(update.LocalDirectories) == 0 {
		update.LocalDirectories = nil
	}
	update.Kind = current.Kind
	update.DetachedRepositories = current.DetachedRepositories
	update.MainConversationID = current.MainConversationID
	update.Name = strings.TrimSpace(update.Name)
	update.Instructions = strings.TrimSpace(update.Instructions)
	update.RootPath = current.RootPath
	update.UserID = current.UserID
	update.WorkspaceID = current.WorkspaceID
	update.CreatedAt = current.CreatedAt
	update.UpdatedAt = time.Now().UTC()
	update.Revision = current.Revision + 1
	if _, err = tx.ExecContext(ctx, `UPDATE projects SET document=?,archived=? WHERE id=? AND workspace=?`, encode(update), update.Archived, update.ID, q.WorkspaceID); err != nil {
		return update, err
	}
	if err = saveProjectCommand(ctx, tx, q, fingerprint, update); err != nil {
		return update, err
	}
	return update, tx.Commit()
}

func (s *Store) archiveProject(ctx context.Context, tx *sql.Tx, q api.Request) (api.Project, error) {
	fingerprint := digest(struct {
		ProjectID string
		Revision  uint64
	}{q.ProjectID, q.ExpectedRevision})
	if response, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, fingerprint); err != nil {
		return api.Project{}, err
	} else if replay {
		var project api.Project
		if json.Unmarshal(response, &project) != nil {
			return project, ErrInvalid
		}
		return project, nil
	}
	project, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, true)
	if err != nil {
		return project, err
	}
	if q.ExpectedRevision == 0 || project.Revision != q.ExpectedRevision {
		return project, ErrConflict
	}
	if project.Archived {
		if err = saveProjectCommand(ctx, tx, q, fingerprint, project); err != nil {
			return project, err
		}
		return project, tx.Commit()
	}
	project.Archived = true
	project.Revision++
	project.UpdatedAt = time.Now().UTC()
	if _, err = tx.ExecContext(ctx, `UPDATE projects SET document=?,archived=1 WHERE id=?`, encode(project), project.ID); err != nil {
		return project, err
	}
	if err = saveProjectCommand(ctx, tx, q, fingerprint, project); err != nil {
		return project, err
	}
	return project, tx.Commit()
}

func (s *Store) listProjectMemories(ctx context.Context, tx *sql.Tx, workspaceID, projectID string, includeDisabled bool) ([]api.ProjectMemory, error) {
	if _, err := s.project(ctx, tx, workspaceID, projectID, true); err != nil {
		return nil, err
	}
	backend := s.projectMemoryBackend()
	if backend == nil {
		return nil, ErrUnavailable
	}
	memories, err := backend.ListProjectMemories(ctx, projectMemoryScope(s.owner, workspaceID, projectID), includeDisabled)
	if err != nil {
		return nil, mapProjectMemoryBackendError(err)
	}
	for index := range memories {
		memories[index].SourceStatus, err = s.projectMemorySourceStatus(ctx, tx, workspaceID, memories[index])
		if err != nil {
			return nil, err
		}
	}
	return memories, nil
}

func (s *Store) upsertProjectMemory(ctx context.Context, tx *sql.Tx, q api.Request) (api.ProjectMemory, error) {
	var memory api.ProjectMemory
	if json.Unmarshal(q.Value, &memory) != nil || memory.ProjectID != q.ProjectID || !validProjectMemory(memory) {
		return memory, ErrInvalid
	}
	if _, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, true); err != nil {
		return memory, err
	}
	memory.Title = strings.TrimSpace(memory.Title)
	memory.Content = strings.TrimSpace(memory.Content)
	memory.SourceStatus = ""
	backend := s.projectMemoryBackend()
	if backend == nil {
		return memory, ErrUnavailable
	}
	if err := s.validateMemorySource(ctx, tx, q.WorkspaceID, q.ProjectID, memory.SourceConversationID, memory.SourceTurnID); err != nil {
		return memory, err
	}
	memory, err := backend.ApplyProjectMemory(ctx, projectmemory.Command{Operation: q.Operation, Scope: projectMemoryScope(s.owner, q.WorkspaceID, q.ProjectID), Memory: memory, ExpectedRevision: q.ExpectedRevision, IdempotencyKey: q.IdempotencyKey})
	if err != nil {
		return memory, mapProjectMemoryBackendError(err)
	}
	return memory, tx.Commit()
}

func (s *Store) validateMemorySource(ctx context.Context, tx *sql.Tx, workspaceID, projectID, conversationID, turnID string) error {
	if conversationID == "" && turnID == "" {
		return nil
	}
	if !validID(conversationID) || !validID(turnID) {
		return ErrInvalid
	}
	conversation, err := s.conversation(ctx, tx, workspaceID, conversationID)
	if err != nil {
		return err
	}
	if conversation.ProjectID != projectID {
		return ErrForbidden
	}
	var sourceCount int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE id=? AND conversation=?`, turnID, conversationID).Scan(&sourceCount); err != nil {
		return err
	}
	if sourceCount != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) projectMemorySourceStatus(ctx context.Context, tx *sql.Tx, workspaceID string, memory api.ProjectMemory) (string, error) {
	if memory.SourceConversationID == "" && memory.SourceTurnID == "" {
		if memory.SourceURI != "" {
			return "", nil
		}
		return "manual", nil
	}
	var available int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM conversations c JOIN turns t ON t.conversation=c.id WHERE c.id=? AND c.workspace=? AND c.deleted=0 AND t.id=?`, memory.SourceConversationID, workspaceID, memory.SourceTurnID).Scan(&available)
	if err != nil {
		return "", err
	}
	if available == 1 {
		return "available", nil
	}
	return "unavailable", nil
}

func (s *Store) deleteProjectMemory(ctx context.Context, tx *sql.Tx, q api.Request) (api.ProjectMemory, error) {
	var requested api.ProjectMemory
	if json.Unmarshal(q.Value, &requested) != nil || requested.ProjectID != q.ProjectID || !validID(requested.ID) {
		return requested, ErrInvalid
	}
	if _, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, true); err != nil {
		return api.ProjectMemory{}, err
	}
	backend := s.projectMemoryBackend()
	if backend == nil {
		return requested, ErrUnavailable
	}
	memory, err := backend.ApplyProjectMemory(ctx, projectmemory.Command{Operation: q.Operation, Scope: projectMemoryScope(s.owner, q.WorkspaceID, q.ProjectID), Memory: requested, ExpectedRevision: q.ExpectedRevision, IdempotencyKey: q.IdempotencyKey})
	if err != nil {
		return memory, mapProjectMemoryBackendError(err)
	}
	return memory, tx.Commit()
}

func projectMemoryScope(user, workspace, project string) projectmemory.Scope {
	return projectmemory.Scope{UserID: user, WorkspaceID: workspace, ProjectID: project}
}

func mapProjectMemoryBackendError(err error) error {
	switch {
	case errors.Is(err, projectmemory.ErrInvalid):
		return ErrInvalid
	case errors.Is(err, projectmemory.ErrConflict):
		return ErrConflict
	case errors.Is(err, projectmemory.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, projectmemory.ErrUnavailable):
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	default:
		return err
	}
}

func jsonHasField(raw json.RawMessage, name string) (bool, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false, err
	}
	_, ok := fields[name]
	return ok, nil
}

// ProjectContext 返回下一轮请求使用的项目说明与 active memory 快照。
func (s *Store) ProjectContext(ctx context.Context, workspaceID, projectID string) (api.ProjectContext, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.ProjectContext{}, err
	}
	defer tx.Rollback()
	project, err := s.project(ctx, tx, workspaceID, projectID, true)
	if err != nil {
		return api.ProjectContext{}, err
	}
	result := api.ProjectContext{Project: project, Memories: []api.ProjectMemory{}}
	return result, tx.Commit()
}
