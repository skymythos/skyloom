package groupchat

import (
	"context"
	"errors"
	"fmt"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// compactSnapshot 在平台生成固定策略的共享摘录，保留精确修订引用。
// 摘录明确有损，不宣称全部原文进入 Prompt；同范围、同 N 只产生一个内容摘要。
func compactSnapshot(s *gc.Snapshot) error {
	coverage := make(map[string]bool)
	for _, event := range s.Messages {
		if event.Source != "im" {
			continue
		}
		gap := event.GroupCoverage
		if gap != "mentions_only" && gap != "subscribed_messages" {
			gap = "unknown"
		}
		coverage[gap] = true
	}
	// 固定顺序属于快照摘要合同，不能随 map 遍历顺序改变。
	s.CoverageGaps = nil
	for _, gap := range []string{"mentions_only", "subscribed_messages", "unknown"} {
		if coverage[gap] {
			s.CoverageGaps = append(s.CoverageGaps, gap)
		}
	}
	s.MaterialMessages = nil
	for _, e := range s.Messages {
		if !e.Deleted && len(e.Attachments) > 0 {
			s.MaterialMessages = append(s.MaterialMessages, gc.MaterialMessage{MessageReference: gc.MessageReference{MessageID: e.MessageID, Revision: e.Revision, Seq: e.Seq, Digest: e.Digest}, Author: e.AuthorLabel(), Attachments: e.Attachments})
		}
	}
	const recentMessages = 64
	if len(s.Messages) <= recentMessages {
		return nil
	}
	older := s.Messages[:len(s.Messages)-recentMessages]
	var out strings.Builder
	out.WriteString("历史消息摘录（excerpt-v1；已截取原文，完整内容按修订引用读取）：\n")
	for _, event := range older {
		text := event.Text
		if event.Deleted {
			text = "[已删除]"
		} else {
			runes := []rune(text)
			if len(runes) > 160 {
				text = string(runes[:160]) + "…"
			}
		}
		fmt.Fprintf(&out, "[%s r%d seq%d] %s: %s\n", event.MessageID, event.Revision, event.Seq, event.AuthorLabel(), text)
		s.SummaryReferences = append(s.SummaryReferences, gc.MessageReference{MessageID: event.MessageID, Revision: event.Revision, Seq: event.Seq, Digest: event.Digest})
		if out.Len() > 2<<20 {
			return ErrWaitingContext
		}
	}
	s.Summary = out.String()
	s.SummaryPolicy = "excerpt-v1"
	s.SummaryThrough = older[len(older)-1].Seq
	s.Messages = append([]gc.Event(nil), s.Messages[len(older):]...)
	return nil
}

// MessageRevision 读取精确原文引用仍重新检查当前成员及历史范围，不把引用当访问凭据。
func (s *Service) MessageRevision(ctx context.Context, p iam.Principal, groupID, topicID, messageID string, revision int64) (gc.Event, error) {
	if messageID == "" || revision < 1 {
		return gc.Event{}, ErrInvalid
	}
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return gc.Event{}, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, groupID, false)
	if e != nil {
		return gc.Event{}, e
	}
	g, e = s.selectTopic(ctx, tx, g, topicID)
	if e != nil {
		return gc.Event{}, e
	}
	if topicID != g.TopicID {
		return gc.Event{}, ErrInvalid
	}
	var key, digest string
	e = tx.QueryRow(ctx, `SELECT body_key,digest FROM fusion_group_events WHERE group_id=$1 AND message_id=$2 AND revision=$3 AND seq>=$4 AND topic_id=$5`, g.ID, messageID, revision, g.Membership.HistoryFrom, g.TopicID).Scan(&key, &digest)
	if errors.Is(e, pgx.ErrNoRows) {
		return gc.Event{}, ErrNotFound
	}
	if e != nil {
		return gc.Event{}, e
	}
	event, e := s.readEvent(ctx, key, digest)
	if e != nil {
		return event, e
	}
	return event, tx.Commit(ctx)
}
