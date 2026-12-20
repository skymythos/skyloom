package nativereport

import (
	"context"
	"encoding/json"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

func materialProgress(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, v *gc.MaterialSummary) error {
	if v == nil || v.State != "processing" {
		return nil
	}
	rows, err := q.Query(ctx, `SELECT attachment_id,state,source FROM fusion_group_material_files WHERE input_id=$1`, v.InputID)
	if err != nil {
		return err
	}
	defer rows.Close()
	indices := map[string]int{}
	for i, s := range v.Sources {
		indices[s.ID] = i
	}
	for rows.Next() {
		var id, state string
		var raw []byte
		if err = rows.Scan(&id, &state, &raw); err != nil {
			return err
		}
		if err = applyMaterialProgress(v, indices, id, state, raw); err != nil {
			return err
		}
	}
	countMaterialStates(v)
	return rows.Err()
}

func applyMaterialProgress(v *gc.MaterialSummary, indices map[string]int, id, state string, raw []byte) error {
	i, ok := indices[id]
	if !ok {
		return ErrInvalid
	}
	v.Sources[i].State = state
	if len(raw) > 2 {
		var source gc.MaterialSource
		if json.Unmarshal(raw, &source) != nil {
			return ErrInvalid
		}
		if source.ID != id {
			return ErrInvalid
		}
		v.Sources[i] = source
	}
	return nil
}
func countMaterialStates(v *gc.MaterialSummary) {
	v.Ready, v.Partial, v.Failed = 0, 0, 0
	for _, s := range v.Sources {
		switch s.State {
		case "ready":
			v.Ready++
		case "partial":
			v.Partial++
		case "failed":
			v.Failed++
		}
	}
}
