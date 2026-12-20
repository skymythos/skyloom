package agentconversationv1

// ProjectLookupRequest 查询当前用户、当前 Workspace 的项目；空 Query 分页列举。
// Query 接受名称、ID 或项目内绝对路径，名称精确匹配优先于部分匹配。
type ProjectLookupRequest struct {
	Query           string `json:"query,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	Offset          int    `json:"offset,omitempty"`
	IncludeArchived bool   `json:"includeArchived,omitempty"`
}

// ProjectIdentity 只携带目录绑定事实，不暴露项目说明或记忆。
type ProjectIdentity struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	RootPath    string `json:"rootPath"`
	Revision    uint64 `json:"revision"`
	Archived    bool   `json:"archived"`
}

type ProjectLookupStatus string

const (
	ProjectLookupList       ProjectLookupStatus = "list"
	ProjectLookupMatched    ProjectLookupStatus = "matched"
	ProjectLookupAmbiguous  ProjectLookupStatus = "ambiguous"
	ProjectLookupCandidates ProjectLookupStatus = "candidates"
	ProjectLookupNotFound   ProjectLookupStatus = "not_found"
)

// ProjectLookupResult 的 Total 是全部匹配数；Items 是本页，NextOffset 表示仍有结果。
// matched 仅用于唯一精确匹配；部分名称匹配始终返回 candidates，要求用户确认。
type ProjectLookupResult struct {
	Status     ProjectLookupStatus `json:"status"`
	Items      []ProjectIdentity   `json:"items"`
	Total      int                 `json:"total"`
	NextOffset *int                `json:"nextOffset,omitempty"`
}
