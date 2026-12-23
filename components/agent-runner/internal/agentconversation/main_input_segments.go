package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

type mainInputSegment struct {
	text     string
	inputID  string
	seen     map[string]bool
	content  []contentv1.Part
	sequence uint64
}

// inputSegment 依据持久原生序号切段，不按到达时间或正文相等猜输入身份。
// 前一段在下一输入消费前保存；重复回执不切掉已经生成的回复。
func inputSegment(ctx context.Context, tx *sql.Tx, conv, turn string, before uint64) (segment mainInputSegment, err error) {
	projection, err := replayNativeProjection(ctx, tx, conv, turn, before)
	return projection.snapshot(), err
}

func replayNativeProjection(ctx context.Context, tx *sql.Tx, conv, turn string, before uint64) (projection nativeSegmentProjection, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT json_extract(document,'$.data') FROM events WHERE conversation=? AND turn=? AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.sequence')<? ORDER BY cursor`, conv, turn, before)
	if err != nil {
		return projection, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		var event native.Event
		if err = rows.Scan(&raw); err != nil {
			return projection, err
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			return projection, err
		}
		projection.append(event)
	}
	return projection, rows.Err()
}

func saveMainInputBoundary(ctx context.Context, tx *sql.Tx, conv string, turn *api.Turn, boundary native.Event, segment mainInputSegment) error {
	if segment.content == nil || segment.seen[boundary.InputID] {
		return nil
	}
	return writeNativeSegment(ctx, tx, conv, turn, segment, time.Now().UTC())
}
