package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const projectLookupPageBudget = 64 << 10

func (s *Store) queryProjects(ctx context.Context, tx *sql.Tx, q api.Request) (any, error) {
	if q.Operation == "project.list" {
		return s.listProjects(ctx, tx, q.WorkspaceID)
	}
	return s.lookupProjects(ctx, tx, q)
}

// lookupProjects 从当前用户的权威元数据读取绑定，不依赖会话是否选择了项目。
// common-tools -> 名称绑定；同名 -> ambiguous；/root/repositories/repo -> /root 所属项目。
// 查询保持只读，归档默认排除；存储、归属或数据错误不会伪装成未找到。
func (s *Store) lookupProjects(ctx context.Context, tx *sql.Tx, q api.Request) (result api.ProjectLookupResult, err error) {
	request, err := parseProjectLookup(q.Value)
	if err != nil {
		return api.ProjectLookupResult{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT document FROM projects WHERE workspace=? AND (? OR archived=0) ORDER BY id`, q.WorkspaceID, request.IncludeArchived)
	if err != nil {
		return api.ProjectLookupResult{}, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	page := projectLookupPage{request: request, items: []api.ProjectIdentity{}}
	for rows.Next() {
		var document []byte
		var project api.Project
		if err = rows.Scan(&document); err != nil {
			return api.ProjectLookupResult{}, err
		}
		if json.Unmarshal(document, &project) != nil {
			return api.ProjectLookupResult{}, ErrInvalid
		}
		if project.UserID != s.owner || project.WorkspaceID != q.WorkspaceID {
			return api.ProjectLookupResult{}, ErrForbidden
		}
		if err = page.consider(project, projectLookupRank(project, request.Query)); err != nil {
			return api.ProjectLookupResult{}, err
		}
	}
	return page.result(), rows.Err()
}

func parseProjectLookup(raw json.RawMessage) (api.ProjectLookupRequest, error) {
	var request api.ProjectLookupRequest
	if json.Unmarshal(raw, &request) != nil {
		return request, ErrInvalid
	}
	request.Query = strings.TrimSpace(request.Query)
	if len(request.Query) > 4096 || request.Limit < 0 || request.Limit > 20 || request.Offset < 0 || request.Offset > 1000000 {
		return request, ErrInvalid
	}
	if request.Limit == 0 {
		request.Limit = 20
	}
	return request, nil
}

func projectLookupRank(project api.Project, query string) int {
	if query == "" {
		return 1
	}
	if query == project.ID {
		return 3
	}
	if filepath.IsAbs(query) {
		root, candidate := filepath.Clean(project.RootPath), filepath.Clean(query)
		if candidate == root || strings.HasPrefix(candidate, root+string(filepath.Separator)) {
			return 4 + len(root)
		}
		return 0
	}
	if strings.EqualFold(query, project.Name) {
		return 2
	}
	if strings.Contains(strings.ToLower(project.Name), strings.ToLower(query)) {
		return 1
	}
	return 0
}

type projectLookupPage struct {
	request api.ProjectLookupRequest
	rank    int
	total   int
	items   []api.ProjectIdentity
	bytes   int
	full    bool
}

func (page *projectLookupPage) consider(project api.Project, rank int) error {
	if rank == 0 || rank < page.rank {
		return nil
	}
	if rank > page.rank {
		*page = projectLookupPage{request: page.request, rank: rank, items: []api.ProjectIdentity{}}
	}
	page.total++
	if page.total <= page.request.Offset || page.full {
		return nil
	}
	item := api.ProjectIdentity{ID: project.ID, WorkspaceID: project.WorkspaceID, Name: project.Name, RootPath: project.RootPath, Revision: project.Revision, Archived: project.Archived}
	return page.append(item)
}

func (page *projectLookupPage) append(item api.ProjectIdentity) error {
	size := len(encode(item))
	if size > projectLookupPageBudget {
		return ErrInvalid
	}
	if len(page.items) == page.request.Limit || page.bytes+size > projectLookupPageBudget {
		page.full = true
		return nil
	}
	page.items = append(page.items, item)
	page.bytes += size
	return nil
}

func (page projectLookupPage) result() api.ProjectLookupResult {
	result := api.ProjectLookupResult{Status: api.ProjectLookupNotFound, Items: page.items, Total: page.total}
	switch {
	case page.request.Query == "":
		result.Status = api.ProjectLookupList
	case page.rank == 1:
		result.Status = api.ProjectLookupCandidates
	case page.total > 1:
		result.Status = api.ProjectLookupAmbiguous
	case page.total == 1:
		result.Status = api.ProjectLookupMatched
	}
	if next := page.request.Offset + len(page.items); next < page.total {
		result.NextOffset = &next
	}
	return result
}
