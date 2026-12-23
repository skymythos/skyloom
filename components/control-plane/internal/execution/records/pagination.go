package records

import (
	"context"
	"encoding/json"
	"math"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

// ListRecordsPage 在同一数据库快照读取业务审计记录及总数，不把所有正文装进应用内存。
func (s *Store) ListRecordsPage(ctx context.Context, scope projectmemory.Scope, offset, limit uint) ([]api.ProjectMemory, int, error) {
	if limit < 1 || limit > 100 || uint64(offset) > math.MaxInt64 {
		return nil, 0, projectmemory.ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT page.document, totals.total FROM (
  SELECT count(*) AS total FROM fusion_operation_records
  WHERE owner=$1 AND namespace=$2 AND document->>'deletedAt' IS NULL
 ) totals LEFT JOIN LATERAL (
  SELECT document FROM fusion_operation_records
  WHERE owner=$1 AND namespace=$2 AND document->>'deletedAt' IS NULL
  ORDER BY document->>'createdAt' DESC,id DESC OFFSET $3 LIMIT $4
 ) page ON true`, scope.UserID, namespace(scope), int64(offset), int64(limit))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, total := []api.ProjectMemory{}, 0
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw, &total); err != nil {
			return nil, 0, err
		}
		if len(raw) == 0 {
			continue
		}
		var value api.ProjectMemory
		if err = json.Unmarshal(raw, &value); err != nil {
			return nil, 0, err
		}
		out = append(out, value)
	}
	return out, total, rows.Err()
}
