package projectmemory

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// PageQuery 查询当前授权范围的一页；游标由存储层产生，调用方不得替换范围。
type PageQuery struct {
	Cursor       string `json:"cursor,omitempty"`
	Size         int    `json:"size,omitempty"`
	Query        string `json:"query,omitempty"`
	ExactContent string `json:"exactContent,omitempty"`
	State        string `json:"state,omitempty"`
	ID           string `json:"id,omitempty"`
}

type Page struct {
	Items      []api.ProjectMemory `json:"items"`
	NextCursor string              `json:"nextCursor"`
}

type Pager interface {
	PageProjectMemories(context.Context, Scope, PageQuery) (Page, error)
}

func (q PageQuery) Normalize() (PageQuery, error) {
	q.Query = strings.TrimSpace(q.Query)
	q.ExactContent = strings.TrimSpace(q.ExactContent)
	if q.Size == 0 {
		q.Size = 20
	}
	if !validPageQueryBounds(q) || !validPageQueryCursor(q.Cursor) || !slices.Contains([]string{"", "all", "enabled", "disabled"}, q.State) {
		return q, ErrInvalid
	}
	return q, nil
}

func validPageQueryBounds(q PageQuery) bool {
	if q.Size < 1 || q.Size > 100 || len(q.Query) > 1024 || len(q.ID) > 256 || len(q.ExactContent) > maxBodyBytes {
		return false
	}
	return q.ExactContent == "" || q.Query != ""
}

func validPageQueryCursor(cursor string) bool {
	if cursor == "" {
		return true
	}
	id, err := uuid.Parse(cursor)
	return err == nil && id.String() == cursor
}

func (q PageQuery) Matches(id, title, content string, disabled bool) bool {
	if q.ID != "" && q.ID != id || q.State == "enabled" && disabled || q.State == "disabled" && !disabled {
		return false
	}
	if q.ExactContent != "" {
		return title == q.Query && content == q.ExactContent
	}
	return q.Query == "" || strings.Contains(strings.ToLower(title+"\n"+content), strings.ToLower(q.Query))
}

func serveMemoryPage(w http.ResponseWriter, r *http.Request, backend Backend, user string) {
	var input struct {
		Scope Scope     `json:"scope"`
		Query PageQuery `json:"query"`
	}
	if !decodeStrict(w, r, &input) {
		return
	}
	if !validScope(input.Scope) || input.Scope.UserID != user {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	pager, ok := backend.(Pager)
	if !ok {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	page, err := pager.PageProjectMemories(r.Context(), input.Scope, input.Query)
	if !writeBackendError(w, err) {
		return
	}
	_ = json.NewEncoder(w).Encode(page)
}
