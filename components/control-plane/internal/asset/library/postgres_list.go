package assetlibrary

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// loadAssets 读取条件命中的资产及其草稿、Release 和维护者。
// 不论命中多少资产，都只执行四次查询，并且在同一个只读事务里，所以结果彼此一致。
// 每个资产的内容与 loadAsset 逐字段相同，顺序由 suffix 中的 ORDER BY 决定。
func loadAssets(ctx context.Context, pool *pgxpool.Pool, suffix string, args []any) ([]Asset, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return loadAssetsFrom(ctx, tx, suffix, args)
}

func loadAssetsFrom(ctx context.Context, tx queryer, suffix string, args []any) ([]Asset, error) {
	values, err := queryAssets(ctx, tx, suffix, args)
	if err != nil || len(values) == 0 {
		return values, err
	}
	ids := make([]string, len(values))
	for index := range values {
		ids[index] = values[index].ID
	}
	return values, attachChildren(ctx, tx, values, ids)
}

func queryAssets(ctx context.Context, q queryer, suffix string, args []any) ([]Asset, error) {
	rows, err := q.Query(ctx, `SELECT `+assetColumns+` FROM marketplace_assets`+suffix, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Asset{}
	for rows.Next() {
		value, scanErr := scanAsset(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// attachChildren 一次读取全部资产的草稿、Release 和维护者，并按资产 ID 放回。
func attachChildren(ctx context.Context, q queryer, values []Asset, ids []string) error {
	drafts, err := collectDrafts(ctx, q, ids)
	if err != nil {
		return err
	}
	releases, err := collectReleases(ctx, q, `WHERE asset_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return err
	}
	maintainers, err := collectMaintainers(ctx, q, ids...)
	if err != nil {
		return err
	}
	for index := range values {
		value := &values[index]
		value.Draft = drafts[value.ID]
		if value.Draft != nil {
			value.UpdatedBy = value.Draft.UpdatedBy
		}
		value.Releases = releases[value.ID]
		if value.Releases == nil {
			value.Releases = []Release{}
		}
		value.MaintainerUserIDs = maintainers[value.ID]
		if value.MaintainerUserIDs == nil {
			value.MaintainerUserIDs = []string{}
		}
	}
	return nil
}

func collectDrafts(ctx context.Context, q queryer, ids []string) (map[string]*Draft, error) {
	rows, err := q.Query(ctx, `SELECT asset_id::text,`+draftColumns+` FROM marketplace_asset_drafts WHERE asset_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*Draft{}
	for rows.Next() {
		var assetID string
		var content []byte
		var draft Draft
		if err = rows.Scan(&assetID, &content, &draft.Revision, &draft.UpdatedBy, &draft.UpdatedAt); err != nil {
			return nil, err
		}
		draft.Content = append(json.RawMessage(nil), content...)
		out[assetID] = &draft
	}
	return out, rows.Err()
}
