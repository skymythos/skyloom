package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"strconv"
	"strings"
)

// applyThreadProgress 只聚合当前代次已持久事件及交付；没有证据时保留缺失。
func applyThreadProgress(ctx context.Context, q queryer, th api.Thread, o *api.ThreadOverview) error {
	progress, err := threadEventProgress(ctx, q, th)
	if err != nil {
		return err
	}
	if d := o.LatestDelivery; d != nil && d.ExecutionStatus == "succeeded" && (progress == nil || !d.CreatedAt.Before(progress.OccurredAt)) {
		summary := "交付已形成，等待核验"
		if strings.TrimSpace(d.Summary) != "" {
			summary = d.Summary
		}
		progress = &api.ThreadProgress{Summary: summary, SourceRef: "delivery:" + d.ID, Kind: "delivery.created", OccurredAt: d.CreatedAt}
	}
	o.Progress = progress
	if progress != nil {
		o.LastProgressAt = &progress.OccurredAt
	}
	return nil
}
func threadEventProgress(ctx context.Context, q queryer, th api.Thread) (*api.ThreadProgress, error) {
	var raw, turnRaw []byte
	err := q.QueryRowContext(ctx, `SELECT e.document,t.document FROM events e JOIN turns t ON t.id=e.turn WHERE t.conversation=? AND COALESCE(json_extract(t.document,'$.executionGeneration'),0)=? AND (
		json_extract(e.document,'$.type') IN ('turn.running','turn.succeeded','turn.failed')
		OR (json_extract(e.document,'$.type')='question.updated' AND json_extract(e.document,'$.data.state') IN ('pending','answered','declined','cancelled'))
		OR (json_extract(e.document,'$.type')='turn.canceled' AND json_extract(t.document,'$.executionStopped')=1)
		OR (json_extract(e.document,'$.type')='agent.acp' AND (
			json_extract(e.document,'$.data.kind') IN ('input_required','question','native_pass','plan')
			OR (json_extract(e.document,'$.data.kind')='tool'
				AND json_extract(e.document,'$.data.status')='completed'
				AND json_extract(e.document,'$.data.data.kind') IN ('edit','execute','delete','move'))
		))
	) ORDER BY e.cursor DESC LIMIT 1`, th.ID, th.ExecutionGeneration).Scan(&raw, &turnRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var event api.Event
	var turn api.Turn
	if json.Unmarshal(raw, &event) != nil || json.Unmarshal(turnRaw, &turn) != nil {
		return nil, ErrInvalid
	}
	kind := threadProgressKind(event)
	at := event.OccurredAt
	if kind == "turn.canceled" && turn.StoppedAt != nil {
		at = *turn.StoppedAt
	}
	return &api.ThreadProgress{Summary: threadProgressSummary(kind), Kind: kind, SourceRef: "turn:" + event.TurnID + "/event:" + strconv.FormatUint(event.Sequence, 10), OccurredAt: at}, nil
}
func threadProgressSummary(kind string) string {
	switch kind {
	case "turn.running":
		return "执行已开始"
	case "turn.succeeded":
		return "执行已结束，等待交付核验"
	case "turn.failed":
		return "执行失败，需要处理"
	case "turn.canceled":
		return "执行已确认停止"
	case "question.answered":
		return "问题已回答"
	case "question.declined", "question.cancelled":
		return "问题已关闭"
	case "agent.native_pass":
		return "已完成阶段自检并继续推进"
	case "agent.plan":
		return "已更新任务执行计划"
	case "agent.tool":
		return "已完成关键工具操作"
	default:
		return "等待问题回答"
	}
}

func threadProgressKind(event api.Event) string {
	if event.Type == "agent.acp" {
		var data struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(event.Data, &data) != nil {
			return "input_required"
		}
		switch data.Kind {
		case "native_pass":
			return "agent.native_pass"
		case "plan":
			return "agent.plan"
		case "tool":
			return "agent.tool"
		default:
			return "input_required"
		}
	}
	if event.Type != "question.updated" {
		return event.Type
	}
	var data struct {
		State string `json:"state"`
	}
	_ = json.Unmarshal(event.Data, &data)
	return "question." + data.State
}
