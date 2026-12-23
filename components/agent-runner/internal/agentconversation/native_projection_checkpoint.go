package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

type nativeProjectionCheckpoint struct {
	Version    int                            `json:"version"`
	Sequence   uint64                         `json:"sequence"`
	InputID    string                         `json:"inputId"`
	Seen       map[string]bool                `json:"seen"`
	ToolInputs map[string]string              `json:"toolInputs"`
	NextPass   bool                           `json:"nextPass"`
	Content    chatcontent.ComposerCheckpoint `json:"content"`
}

// nativeProjection 恢复最后提交的投影水位；旧库仅在首次追加时回放一次历史。
// 检查点与正文、原始事件同事务写入，回滚或失败不能把水位推进到未提交帧。
func nativeProjection(ctx context.Context, tx *sql.Tx, conv, turn string, last uint64) (nativeSegmentProjection, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM native_projections WHERE turn=?`, turn).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return replayNativeProjection(ctx, tx, conv, turn, last+1)
	}
	if err != nil {
		return nativeSegmentProjection{}, err
	}
	var saved nativeProjectionCheckpoint
	if json.Unmarshal(raw, &saved) != nil || saved.Version != 1 || saved.Sequence > last {
		return nativeSegmentProjection{}, ErrConflict
	}
	if saved.Seen == nil || saved.ToolInputs == nil {
		return nativeSegmentProjection{}, ErrInvalid
	}
	content, err := chatcontent.RestoreComposer(saved.Content)
	if err != nil {
		return nativeSegmentProjection{}, errors.Join(ErrInvalid, err)
	}
	projection := nativeSegmentProjection{
		segment: mainInputSegment{inputID: saved.InputID, seen: saved.Seen, sequence: saved.Sequence},
		content: content, toolInputs: saved.ToolInputs, nextPass: saved.NextPass,
	}
	if saved.Sequence < last {
		err = catchUpNativeProjection(ctx, tx, conv, turn, last, &projection)
	}
	return projection, err
}

// 旧版本续写或中断升级留下较旧水位时，只回放检查点之后的帧；领先于日志则拒绝。
func catchUpNativeProjection(ctx context.Context, tx *sql.Tx, conv, turn string, last uint64, projection *nativeSegmentProjection) (err error) {
	rows, err := tx.QueryContext(ctx, `SELECT json_extract(document,'$.data') FROM events WHERE conversation=? AND turn=? AND json_valid(document) AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.sequence')>? AND json_extract(document,'$.data.sequence')<=? ORDER BY cursor`, conv, turn, projection.segment.sequence, last)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		var event native.Event
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		if json.Unmarshal(raw, &event) != nil || event.Sequence != projection.segment.sequence+1 {
			return ErrConflict
		}
		projection.append(event)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if projection.segment.sequence != last {
		return ErrConflict
	}
	return nil
}

func saveNativeProjection(ctx context.Context, tx *sql.Tx, turn string, p *nativeSegmentProjection) error {
	saved := nativeProjectionCheckpoint{
		Version: 1, Sequence: p.segment.sequence, InputID: p.segment.inputID, Seen: p.segment.seen,
		ToolInputs: p.toolInputs, NextPass: p.nextPass, Content: p.content.Checkpoint(),
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO native_projections(turn,document) VALUES(?,?) ON CONFLICT(turn) DO UPDATE SET document=excluded.document`, turn, encode(saved))
	return err
}
