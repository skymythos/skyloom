package memoryquery

import (
	"net/http"
	"strconv"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

// Decode 统一记忆管理查询的分页参数；额外选择字段仍由各业务入口授权。
func Decode(r *http.Request, fields ...decode.Field) (projectmemory.PageQuery, decode.Values, error) {
	fields = append(fields, decode.Field{Name: "cursor"}, decode.Field{Name: "size"}, decode.Field{Name: "query"}, decode.Field{Name: "state"}, decode.Field{Name: "id"})
	values, err := decode.Query(r, decode.Spec{Fields: fields})
	if err != nil {
		return projectmemory.PageQuery{}, values, err
	}
	query := projectmemory.PageQuery{Cursor: values.String("cursor"), Query: values.String("query"), State: values.String("state"), ID: values.String("id")}
	if raw := values.String("size"); raw != "" {
		query.Size, err = strconv.Atoi(raw)
		if err != nil || query.Size < 1 {
			return query, values, decode.ErrInvalidQuery
		}
	}
	query, err = query.Normalize()
	if err != nil {
		return query, values, decode.ErrInvalidQuery
	}
	return query, values, nil
}
