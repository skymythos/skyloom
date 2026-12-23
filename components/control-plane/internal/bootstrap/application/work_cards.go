package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

type workCard struct {
	MessageID, TopicID, Digest string
	Revision, Seq              int64
}

func workCardText(w nativereport.Work, owner string) string {
	states := map[string]string{"active": "进行中", "paused": "等待发起人处理", "cancelling": "正在停止", "completed": "已完成", "failed": "执行失败", "cancelled": "已停止", "expired": "已过期"}
	state := states[w.State]
	if state == "" {
		state = "状态待确认"
	}
	text := fmt.Sprintf("**%s**\n任务编号：%s\n发起人：%s\n执行：%s · 需求 v%d\n", w.Title, publicWorkLabel(w.ID), owner, state, w.RequirementRevision)
	if w.Phase != "" {
		text += "任务阶段：" + workPhaseLabel(w.Phase) + "\n"
	}
	text += workMaterialText(w.Materials)
	if w.Report == nil {
		return text + "报告：尚未生成\n群成员可直接查看工作卡和已发布报告。"
	}
	v := w.Report
	status := workCardReportState(*v)
	text += fmt.Sprintf("报告 v%d · 需求 v%d：%s\n", v.Number, v.RequirementRevision, status)
	if v.Summary != "" {
		text += "结论摘要：" + publicReportSummary(v.Summary) + "\n"
	}
	// 权限未核验的文档不提前放入群卡；群发送 unknown 不影响已核验的阅读权限。
	if v.State == "queued" && v.URL != "" {
		text += "[阅读云文档](" + v.URL + ")\n"
	}
	return text + "工作进展与报告保留在原对话中。其他群成员阅读无需绑定 SkyMythos。"
}

func workCardReportState(v nativereport.Version) string {
	switch v.DeliveryState {
	case "delivered":
		return "已发布到群"
	case "unknown":
		return "群发送结果未知，需要核对"
	case "failed":
		return "群发送失败"
	}
	switch v.State {
	case "creating_unknown":
		return "云文档创建结果未知，需要核对"
	case "document_created":
		return "云文档已创建，群阅读权限或发布待完成"
	case "queued":
		return "群阅读权限已核验，等待发到群里"
	default:
		return "报告已生成，等待云文档发布"
	}
}

func (r *workReports) projectCard(ctx context.Context, p iam.Principal, root collaborationrun.Root) error {
	if root.Audience.Kind != "group" {
		return nil
	}
	scope, err := r.scope(ctx, p, root)
	if err != nil {
		return err
	}
	if err = r.authorizeSource(ctx, scope); err != nil {
		return err
	}
	tx, err := r.store.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "work-card:"+root.ID); err != nil {
		return err
	}
	return r.persistCard(ctx, tx, p, scope)
}

func (r *workReports) persistCard(ctx context.Context, tx pgx.Tx, p iam.Principal, scope nativereport.Scope) error {
	w, err := r.store.GetWork(ctx, scope.RootID)
	if err != nil {
		return err
	}
	owner := p.DisplayName
	if owner == "" {
		owner = "任务发起人"
	}
	text := workCardText(w, owner)
	card, err := readWorkCard(ctx, tx, scope.RootID)
	if err != nil {
		return err
	}
	if card.Digest == gc.Digest([]byte(text)) {
		return tx.Commit(ctx)
	}
	if card.MessageID != "" {
		var state string
		if err = tx.QueryRow(ctx, `SELECT state FROM fusion_group_outbox WHERE topic_id=$1 AND seq=$2`, card.TopicID, card.Seq).Scan(&state); err != nil {
			return err
		}
		if state != "delivered" {
			return groups.ErrWaitingContext
		}
	}
	sent, err := r.queueCard(ctx, p, scope, card, text)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_work_cards(root_id,message_id,revision,seq,body_digest,topic_id) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(root_id) DO UPDATE SET revision=EXCLUDED.revision,seq=EXCLUDED.seq,body_digest=EXCLUDED.body_digest,checked_at=now()`, scope.RootID, sent.Event.MessageID, sent.Event.Revision, sent.Event.Seq, gc.Digest([]byte(text)), scope.TopicID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func publicWorkLabel(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func publicReportSummary(summary string) string {
	runes := []rune(summary)
	if len(runes) > 600 {
		return string(runes[:600]) + "…"
	}
	return summary
}

func readWorkCard(ctx context.Context, tx pgx.Tx, id string) (workCard, error) {
	var card workCard
	err := tx.QueryRow(ctx, `SELECT message_id,revision,seq,body_digest,topic_id FROM fusion_work_cards WHERE root_id=$1`, id).Scan(&card.MessageID, &card.Revision, &card.Seq, &card.Digest, &card.TopicID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return card, err
}

func (r *workReports) queueCard(ctx context.Context, p iam.Principal, s nativereport.Scope, c workCard, text string) (groups.SendResult, error) {
	request := groups.SendAgentRequest{EmployeeID: s.EmployeeID, SendRequest: groups.SendRequest{Publication: &groups.Publication{RootID: s.RootID, Kind: "card", ID: s.RootID}, GroupChatID: s.GroupID, TopicID: s.TopicID, Text: text, DeliveryChannel: &groups.Channel{Provider: s.Provider, InstallationID: s.InstallationID, ExternalGroupID: s.ExternalChatID}, IdempotencyKey: fmt.Sprintf("work-card:%s:%d:%s", s.RootID, c.Revision+1, gc.Digest([]byte(text)))}}
	var original string
	if err := r.store.Pool.QueryRow(ctx, `SELECT message_id FROM fusion_group_invocations WHERE id=$1`, s.InvocationID).Scan(&original); err != nil {
		return groups.SendResult{}, err
	}
	request.ReplyTo = original
	if c.MessageID == "" {
		return r.groups.SendAgent(ctx, p, request)
	}
	return r.groups.ReviseAgent(ctx, p, request, c.MessageID, c.Revision)
}

func (r *workReports) reconcileCards(ctx context.Context) error {
	rows, err := r.store.Pool.Query(ctx, `SELECT r.id,r.owner_user_id FROM collaboration_roots r JOIN fusion_work_presentations p ON p.root_id=r.id WHERE r.contract_version=2 AND r.audience_kind='group' ORDER BY p.updated_at,r.id LIMIT 50`)
	if err != nil {
		return err
	}
	ids, err := readCardRoots(rows)
	rows.Close()
	if err != nil {
		return err
	}
	return r.projectCards(ctx, ids)
}

func readCardRoots(rows pgx.Rows) ([][2]string, error) {
	var ids [][2]string
	for rows.Next() {
		var id [2]string
		if err := rows.Scan(&id[0], &id[1]); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (r *workReports) projectCards(ctx context.Context, ids [][2]string) error {
	var joined error
	for _, id := range ids {
		// 轮转失败项，权限撤销或未知回执不能阻塞后面的工作。
		_, err := r.store.Pool.Exec(ctx, `UPDATE fusion_work_presentations SET updated_at=now() WHERE root_id=$1`, id[0])
		if err != nil {
			return err
		}
		p, e := r.auto.authority.principals.ResolveActivePrincipal(ctx, id[1])
		if e != nil || p.IsService() || p.Status != iam.UserActive {
			continue
		}
		root, e := r.auto.repo.GetRoot(ctx, id[0])
		if e == nil {
			e = r.projectCard(iam.WithPrincipal(ctx, p), p, root)
		}
		joined = errors.Join(joined, e)
	}
	return joined
}
