package nativereport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

func workMaterials(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, root string, revision int64) (*gc.MaterialSummary, error) {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT summary FROM fusion_work_material_versions WHERE root_id=$1 AND $2>=0 ORDER BY revision DESC LIMIT 1`, root, revision).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v *gc.MaterialSummary
	if json.Unmarshal(raw, &v) != nil {
		return nil, ErrInvalid
	}
	if reader, ok := q.(interface {
		Query(context.Context, string, ...any) (pgx.Rows, error)
	}); ok {
		if err := materialProgress(ctx, reader, v); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (p Postgres) Materials(ctx context.Context, root string, revision int64) (*gc.MaterialSummary, error) {
	return workMaterials(ctx, p.Pool, root, revision)
}

// BindMaterials 为 Work 单独编号材料输入，不改变需求版本；报告保留当时的完整摘要。
func (p Postgres) BindMaterials(ctx context.Context, scope Scope, v *gc.MaterialSummary) error {
	if v == nil {
		return nil
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockWork(ctx, tx, scope); err != nil {
		return err
	}
	if err = bindMaterialVersion(ctx, tx, scope, v); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// 材料覆盖说明由服务器追加，模型遗漏引用或解析缺口时，公开版本仍保留实际输入事实。
func materialAppendix(v *gc.MaterialSummary) string {
	if v == nil {
		return ""
	}
	intro := fmt.Sprintf("\n\n## 本版材料来源与解析范围\n\n材料 %d 份：文字可用 %d，部分解析 %d，失败 %d。图片 OCR 不代表图形理解；Excel 公式使用缓存值，未执行重算。\n", v.Total, v.Ready, v.Partial, v.Failed)
	var text strings.Builder
	if v.AcceptedPartial {
		intro += "发起人已明确允许部分材料交付；缺失材料不作为结论依据。\n"
	}
	text.WriteString(intro)
	for _, s := range v.Sources {
		name, _ := json.Marshal(s.Name)
		states := map[string]string{"ready": "文字可用", "partial": "部分解析", "failed": "失败"}
		fmt.Fprintf(&text, "\n- 材料 %s：%s；来源消息 %s；状态 %s", s.ID, name, s.MessageID, states[s.State])
		if s.SourceURL != "" {
			fmt.Fprintf(&text, "；[打开原消息](%s)", s.SourceURL)
		}
		if s.FailureCode != "" {
			text.WriteString("；缺口 " + groupmaterials.FailureLabel(s.FailureCode))
		}
		if len(s.Locations) > 0 {
			fmt.Fprintf(&text, "；共 %d 个文本位置，位置节选：%s", s.SectionCount, strings.Join(s.Locations[:min(len(s.Locations), 10)], ", "))
		}
	}
	return text.String() + "\n"
}
