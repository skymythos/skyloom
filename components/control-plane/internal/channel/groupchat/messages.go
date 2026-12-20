package groupchat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Send 只提交群消息；ActorID 是定向员工目标，不授予 RoleUse，也不创建 Turn。
func (s *Service) Send(ctx context.Context, p iam.Principal, r SendRequest) (SendResult, error) {
	return s.append(ctx, p, r, "web", r.IdempotencyKey, "", 0, false)
}
func (s *Service) Revise(ctx context.Context, p iam.Principal, r RevisionRequest) (SendResult, error) {
	if r.MessageID == "" || r.ExpectedRevision < 1 {
		return SendResult{}, ErrInvalid
	}
	return s.append(ctx, p, r.SendRequest, "web", r.IdempotencyKey, r.MessageID, r.ExpectedRevision, r.Deleted)
}
func (s *Service) append(ctx context.Context, p iam.Principal, r SendRequest, source, key, messageID string, expected int64, deleted bool) (SendResult, error) {
	return s.appendAs(ctx, p, r, source, key, messageID, expected, deleted, "")
}
func (s *Service) appendAs(ctx context.Context, p iam.Principal, r SendRequest, source, key, messageID string, expected int64, deleted bool, authorActorID string, invocationSources ...*InvocationSource) (SendResult, error) {
	var invocation *InvocationSource
	if len(invocationSources) > 0 {
		invocation = invocationSources[0]
	}
	if key == "" || len(key) > 500 || len(r.Text) > 64<<10 || (!deleted && strings.TrimSpace(r.Text) == "" && len(r.Content) == 0) || (deleted && (r.Text != "" || len(r.Content) != 0)) {
		return SendResult{}, ErrInvalid
	}
	var contentValid bool
	r.Content, contentValid = sanitizeGroupContent(r.Content)
	if !contentValid {
		return SendResult{}, ErrInvalid
	}
	if r.Content != nil && strings.TrimSpace(chatcontent.Text(r.Content)) != strings.TrimSpace(r.Text) {
		return SendResult{}, ErrInvalid
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return SendResult{}, err
	}
	defer rollback(ctx, tx)
	g, err := s.authorized(ctx, tx, p, r.GroupChatID, true)
	if err != nil {
		return SendResult{}, err
	}
	g, err = s.selectTopic(ctx, tx, g, r.TopicID)
	if err != nil {
		return SendResult{}, err
	}
	if source == "web" && g.CanonicalGroupChatID != "" {
		// 旧客户端必须先读取合并目标，不能在已隐藏的旧群继续写入不同步的消息。
		return SendResult{}, ErrConflict
	}
	if r.TopicID == "" {
		return SendResult{}, ErrInvalid
	}
	requestKey := hash([]string{source, p.SubjectID, key})
	if source == "im" {
		requestKey = hash([]string{source, key})
	}
	semanticRequest := r
	if source == "im" {
		// @目标属于每个安装的调用授权，不属于真人消息正文身份。
		semanticRequest.ActorID = ""
		semanticRequest.TopicID = ""
	}
	digest := sendRequestDigest(p.SubjectID, authorActorID, semanticRequest, messageID, expected, deleted)
	var bodyKey, prior, bodyDigest, state string
	err = tx.QueryRow(ctx, `SELECT body_key,request_digest,digest,delivery_state,topic_id FROM fusion_group_events WHERE group_id=$1 AND (request_key=$2 OR ($3<>'' AND source='im' AND external_message_id=$3))`, g.ID, requestKey, r.ExternalMessageID).Scan(&bodyKey, &prior, &bodyDigest, &state, &g.TopicID)
	if err == nil {
		event, e := s.readEvent(ctx, bodyKey, bodyDigest)
		if e != nil {
			return SendResult{}, e
		}
		if source != "im" && prior != digest && !matchesLegacySend(prior, p.SubjectID, authorActorID, semanticRequest, messageID, expected, deleted, event) {
			return SendResult{}, ErrConflict
		}
		if source == "im" && (event.SenderID != p.SubjectID || event.ActorID != "" || event.Text != r.Text || event.ReplyTo != r.ReplyTo || event.Deleted) {
			return SendResult{}, ErrConflict
		}
		g, e = s.selectTopic(ctx, tx, g, g.TopicID)
		if e != nil {
			return SendResult{}, e
		}
		if event.Seq < g.Membership.HistoryFrom {
			return SendResult{}, ErrForbidden
		}
		invocationEvent := event
		invocationEvent.TargetActorID = r.ActorID
		if e = enqueueInvocation(ctx, tx, g, invocationEvent, invocation); e != nil {
			return SendResult{}, e
		}
		return SendResult{Event: event, DeliveryState: state, Replayed: true}, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return SendResult{}, err
	}
	revision := int64(1)
	if messageID != "" {
		var author, actor string
		err = tx.QueryRow(ctx, `SELECT sender_id,actor_id,revision FROM fusion_group_events WHERE group_id=$1 AND message_id=$2 AND topic_id=$3 ORDER BY revision DESC LIMIT 1`, g.ID, messageID, g.TopicID).Scan(&author, &actor, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return SendResult{}, ErrNotFound
		}
		if err != nil {
			return SendResult{}, err
		}
		if author != p.SubjectID || !revisionActorAllowed(source, actor, authorActorID) {
			return SendResult{}, ErrForbidden
		}
		if revision != expected {
			return SendResult{}, ErrConflict
		}
		revision++
	} else {
		messageID = uuid.NewString()
	}
	if r.ReplyTo != "" {
		var visible bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_group_events WHERE group_id=$1 AND message_id=$2 AND seq >= $3 AND topic_id=$4)`, g.ID, r.ReplyTo, g.Membership.HistoryFrom, g.TopicID).Scan(&visible)
		if err != nil {
			return SendResult{}, err
		}
		if !visible {
			return SendResult{}, ErrForbidden
		}
	}
	content := chatcontent.Clone(r.Content)
	if content == nil && !deleted {
		content = groupLegacyContent(r.Text, r.UIArtifacts)
	}
	event := gc.Event{Content: content, ContentRevision: revision, MessageID: messageID, Seq: g.CommittedSeq + 1, Revision: revision, SenderID: p.SubjectID, ActorID: authorActorID, TargetActorID: r.ActorID, ReplyTo: r.ReplyTo, Source: source, Deleted: deleted, Text: r.Text, Digest: gc.Digest([]byte(r.Text))}
	body, marshalErr := marshalGroupEvent(event)
	if marshalErr != nil {
		return SendResult{}, marshalErr
	}
	bodyDigest = gc.Digest(body)
	bodyKey = fmt.Sprintf("org/groupchats/%s/events/%s", g.ID, bodyDigest)
	// 先确认对象可读，再提交 PG 索引和 outbox。PG 回滚可能留下无引用对象，但不会形成虚假水位。
	if err = s.putVerified(ctx, bodyKey, body); err != nil {
		return SendResult{}, err
	}
	state = "not_required"
	var route Channel
	if source == "web" || source == "agent" {
		var bound bool
		route, bound, err = selectDeliveryChannel(ctx, tx, g, event, r.DeliveryChannel)
		if err != nil {
			return SendResult{}, err
		}
		if bound {
			state = "pending"
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_events(group_id,topic_id,seq,message_id,revision,sender_id,actor_id,target_actor_id,reply_to,source,deleted,body_key,digest,request_key,request_digest,delivery_state,external_message_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, g.ID, g.TopicID, event.Seq, event.MessageID, event.Revision, event.SenderID, event.ActorID, event.TargetActorID, event.ReplyTo, source, deleted, bodyKey, bodyDigest, requestKey, digest, state, r.ExternalMessageID)
	if err != nil {
		return SendResult{}, err
	}
	if state == "pending" {
		thread, e := selectDeliveryThread(ctx, tx, g, event, route)
		if e != nil {
			return SendResult{}, e
		}
		publication, marshalErr := json.Marshal(r.Publication)
		if marshalErr != nil {
			return SendResult{}, marshalErr
		}
		_, err = tx.Exec(ctx, `INSERT INTO fusion_group_outbox(group_id,topic_id,seq,provider,installation_id,external_group_id,external_thread_id,publication,progress_execution_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, g.ID, g.TopicID, event.Seq, route.Provider, route.InstallationID, route.ExternalGroupID, thread, publication, r.ProgressExecutionID)
		if err != nil {
			return SendResult{}, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE fusion_group_topics SET committed_seq=$2 WHERE id=$1`, g.TopicID, event.Seq)
	if err != nil {
		return SendResult{}, err
	}
	if err = enqueueInvocation(ctx, tx, g, event, invocation); err != nil {
		return SendResult{}, err
	}
	return SendResult{Event: event, DeliveryState: state}, tx.Commit(ctx)
}

func sendRequestDigest(sender, actor string, request SendRequest, messageID string, expected int64, deleted bool) string {
	return hash(struct {
		Sender      string
		Actor       string
		R           SendRequest
		M           string
		Expected    int64
		Deleted     bool
		Publication *Publication     `json:",omitempty"`
		UIArtifacts []gc.UIArtifact  `json:",omitempty"`
		Content     []contentv1.Part `json:",omitempty"`
	}{sender, actor, request, messageID, expected, deleted, request.Publication, request.UIArtifacts, request.Content})
}

func matchesLegacySend(prior, sender, actor string, request SendRequest, messageID string, expected int64, deleted bool, event gc.Event) bool {
	if len(request.Content) == 0 || !reflect.DeepEqual(request.Content, event.Content) {
		return false
	}
	legacy := request
	legacy.Content, legacy.UIArtifacts = nil, event.UIArtifacts
	return prior == sendRequestDigest(sender, actor, legacy, messageID, expected, deleted)
}

func revisionActorAllowed(source, original, current string) bool {
	if source == "agent" {
		return original == current
	}
	return original == ""
}
func (s *Service) putVerified(ctx context.Context, key string, b []byte) error {
	digest, err := s.bodies.Put(ctx, key, b, "application/json")
	if err != nil {
		return err
	}
	if digest != gc.Digest(b) {
		return ErrWaitingContext
	}
	actual, err := s.bodies.Get(ctx, key, int64(len(b)))
	if err != nil {
		return err
	}
	if gc.Digest(actual) != digest {
		return ErrWaitingContext
	}
	return nil
}
func (s *Service) readEvent(ctx context.Context, key, digest string) (gc.Event, error) {
	b, e := s.bodies.Get(ctx, key, maxGroupEventBytes)
	if e != nil {
		return gc.Event{}, fmt.Errorf("%w: body unavailable", ErrWaitingContext)
	}
	if gc.Digest(b) != digest {
		return gc.Event{}, ErrWaitingContext
	}
	var event gc.Event
	if json.Unmarshal(b, &event) != nil || gc.Digest([]byte(event.Text)) != event.Digest {
		return gc.Event{}, ErrWaitingContext
	}
	if event.Content == nil && !event.Deleted {
		event.Content = groupLegacyContent(event.Text, event.UIArtifacts)
	}
	if event.ContentRevision == 0 && len(event.Content) > 0 {
		event.ContentRevision = event.Revision
	}
	return event, nil
}

// Messages 返回持久增量；generation 不匹配拒绝，过滤历史段仍推进 coveredThrough。
func (s *Service) Messages(ctx context.Context, p iam.Principal, r ReadRequest) (gc.Page, error) {
	page, _, err := s.messages(ctx, p, r, false)
	return page, err
}

// MessagesWithAuthorIDs 在同一授权事务内返回已覆盖可见历史涉及的身份 ID；
// 名称由 HTTP 层实时解析，不能进入不可变 Event 或 Snapshot。
func (s *Service) MessagesWithAuthorIDs(ctx context.Context, p iam.Principal, r ReadRequest) (gc.Page, []string, error) {
	return s.messages(ctx, p, r, true)
}

func (s *Service) messages(ctx context.Context, p iam.Principal, r ReadRequest, includeAuthorIDs bool) (gc.Page, []string, error) {
	tx, e := s.db.Begin(ctx)
	if e != nil {
		return gc.Page{}, nil, e
	}
	defer rollback(ctx, tx)
	g, e := s.authorized(ctx, tx, p, r.GroupChatID, false)
	if e != nil {
		return gc.Page{}, nil, e
	}
	if e = s.syncLegacyHistory(ctx, tx, g.ID); e != nil {
		return gc.Page{}, nil, e
	}
	g, e = s.selectTopic(ctx, tx, g, r.TopicID)
	if e != nil {
		return gc.Page{}, nil, e
	}
	out, e := s.page(ctx, tx, g, r)
	if e != nil {
		return out, nil, e
	}
	out.DeliveryStates = map[string]string{}
	// 空增量页也刷新已覆盖消息的真实投递状态；只查当前授权历史，不重读正文。
	rows, e := tx.Query(ctx, `SELECT DISTINCT ON(e.message_id) e.message_id,COALESCE(o.state,origin.delivery_state,e.delivery_state)
 FROM fusion_group_events e LEFT JOIN fusion_group_legacy_events l ON l.topic_id=e.topic_id AND l.seq=e.seq
 LEFT JOIN fusion_group_events origin ON origin.topic_id=l.origin_topic_id AND origin.seq=l.origin_seq
 LEFT JOIN fusion_group_outbox o ON o.topic_id=l.origin_topic_id AND o.seq=l.origin_seq
 WHERE e.topic_id=$1 AND e.seq<=$2 AND e.seq>=$3 AND COALESCE(o.state,origin.delivery_state,e.delivery_state)<>'not_required' ORDER BY e.message_id,e.revision DESC`, g.TopicID, out.CoveredThrough, g.Membership.HistoryFrom)
	if e != nil {
		return out, nil, e
	}
	for rows.Next() {
		var id, state string
		if e = rows.Scan(&id, &state); e != nil {
			rows.Close()
			return out, nil, e
		}
		out.DeliveryStates[id] = state
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return out, nil, e
	}
	if !includeAuthorIDs {
		return out, nil, tx.Commit(ctx)
	}
	// 空增量页也重查已覆盖历史中的身份，使改名在后续轮询中生效。
	rows, e = tx.Query(ctx, `SELECT DISTINCT author.id FROM fusion_group_events e
 CROSS JOIN LATERAL unnest(ARRAY[e.sender_id,e.actor_id,e.target_actor_id]) AS author(id)
 WHERE e.group_id=$1 AND e.topic_id=$2 AND e.seq BETWEEN $3 AND $4 AND author.id<>''`, g.ID, g.TopicID, g.Membership.HistoryFrom, out.CoveredThrough)
	if e != nil {
		return out, nil, e
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return out, nil, e
		}
		ids = append(ids, id)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return out, nil, e
	}
	return out, ids, tx.Commit(ctx)
}
func (s *Service) page(ctx context.Context, tx pgx.Tx, g Group, r ReadRequest) (gc.Page, error) {
	if r.TopicID != g.TopicID || r.AfterSeq < 0 || r.AfterSeq > g.CommittedSeq || r.Generation != "" && r.Generation != g.Generation {
		return gc.Page{}, ErrConflict
	}
	if r.Limit == 0 {
		r.Limit = 100
	}
	if r.Limit < 1 || r.Limit > 1000 {
		return gc.Page{}, ErrInvalid
	}
	end := g.CommittedSeq
	if r.CutoffSeq != nil {
		end = *r.CutoffSeq
		if end > g.CommittedSeq || end < r.AfterSeq {
			return gc.Page{}, ErrWaitingContext
		}
	}
	if end-r.AfterSeq > int64(r.Limit) {
		end = r.AfterSeq + int64(r.Limit)
	}
	out := gc.Page{GroupChatID: g.ID, TopicID: g.TopicID, Generation: g.Generation, AudienceRevision: g.AudienceRevision, ProjectionScope: scope(g), AfterSeq: r.AfterSeq, CoveredThrough: end, CommittedSeq: g.CommittedSeq, Events: []gc.Event{}}
	rows, e := tx.Query(ctx, `SELECT body_key,digest FROM fusion_group_events WHERE group_id=$1 AND seq>$2 AND seq<=$3 AND seq >= $4 AND topic_id=$5 ORDER BY seq`, g.ID, r.AfterSeq, end, g.Membership.HistoryFrom, g.TopicID)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var key, d string
		if e = rows.Scan(&key, &d); e != nil {
			return out, e
		}
		event, err := s.readEvent(ctx, key, d)
		if err != nil {
			return out, err
		}
		out.Events = append(out.Events, event)
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	start := r.AfterSeq + 1
	if start < g.Membership.HistoryFrom {
		start = g.Membership.HistoryFrom
	}
	expected := end - start + 1
	if expected < 0 {
		expected = 0
	}
	if int64(len(out.Events)) != expected {
		return out, ErrWaitingContext
	}
	for i, event := range out.Events {
		if event.Seq != start+int64(i) {
			return out, ErrWaitingContext
		}
	}
	return out, nil
}

// maxGroupEventBytes 同时约束最终写入与读取；包含正文 JSON 转义及完整 UI。
const maxGroupEventBytes = 1 << 20

func marshalGroupEvent(event gc.Event) ([]byte, error) {
	if len(event.UIArtifacts) > 8 {
		return nil, ErrInvalid
	}
	for _, artifact := range event.UIArtifacts {
		if len(artifact.Candidate) > 64<<10 || !json.Valid(artifact.Candidate) {
			return nil, ErrInvalid
		}
	}
	var contentValid bool
	event.Content, contentValid = sanitizeGroupContent(event.Content)
	if !contentValid {
		return nil, ErrInvalid
	}
	body, err := json.Marshal(event)
	if err != nil || len(body) > maxGroupEventBytes {
		return nil, ErrInvalid
	}
	return body, nil
}

func groupLegacyContent(text string, artifacts []gc.UIArtifact) []contentv1.Part {
	legacy := make([]contentv1.Artifact, 0, len(artifacts))
	for _, artifact := range artifacts {
		legacy = append(legacy, contentv1.Artifact{ToolCallID: artifact.ToolCallID, Candidate: artifact.Candidate})
	}
	return chatcontent.FromResult(text, legacy)
}

func sanitizeGroupContent(parts []contentv1.Part) ([]contentv1.Part, bool) {
	parts = chatcontent.Clone(parts)
	seen := make(map[string]bool, len(parts))
	tools := make(map[string]bool)
	var validator chatcontent.Composer
	for i, part := range parts {
		if part.ID == "" || seen[part.ID] {
			return nil, false
		}
		seen[part.ID] = true
		switch part.Type {
		case "text":
			if len(part.Text) > 64<<10 {
				return nil, false
			}
		case "ui":
			if part.Format != "fusion.ui/1" || tools[part.ToolCallID] || !validator.Present(part.ToolCallID, part.Candidate) {
				return nil, false
			}
			parts[i].Candidate, _ = chatcontent.Document(part.Candidate)
			tools[part.ToolCallID] = true
		default:
			return nil, false
		}
	}
	return parts, true
}
