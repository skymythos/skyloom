package application

import (
	"context"
	"encoding/json"
	"errors"

	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/jackc/pgx/v5"
)

// Progress object writes hold the same group row lock as confirmed dissolution.
// Once confirmation returns, no delayed projection can recreate deleted bodies.
func (s postgresGroupExecutions) progressWrite(ctx context.Context, id string, write func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var groupID string
	err = tx.QueryRow(ctx, `SELECT group_id FROM fusion_group_executions WHERE id=$1`, id).Scan(&groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return groups.ErrForbidden
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT fusion_require_live_execution_group($1)`, groupID); err != nil {
		return errors.Join(groups.ErrForbidden, err)
	}
	if err = write(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s postgresGroupExecutions) saveProgressBody(ctx context.Context, v groupExecutionIntent, raw []byte, sequence uint64, rank int) error {
	return s.progressWrite(ctx, v.ID, func(tx pgx.Tx) error {
		digest := gc.Digest(raw)
		key := "org/group-progress/" + v.ID + "/body/" + digest
		var stored string
		err := tx.QueryRow(ctx, `SELECT body_digest FROM fusion_group_execution_cards WHERE execution_id=$1`, v.ID).Scan(&stored)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if stored != digest {
			if _, err = s.bodies.Put(ctx, key, raw, "application/json"); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO fusion_group_execution_cards(execution_id,body_key,body_digest,source_cursor,status_rank)
 SELECT $1,$2,$3,$4,$5 WHERE EXISTS(SELECT 1 FROM fusion_group_invocations i JOIN fusion_group_executions e ON e.message_id=i.message_id AND e.group_id=i.group_id AND e.topic_id=i.topic_id AND e.owner_id=i.owner_id AND e.employee_id=i.employee_id WHERE e.id=$1 AND e.state IN ('pending','accepted') AND e.reply_message_id='' AND i.provider IN ('lark','feishu','slack'))
 ON CONFLICT(execution_id) DO UPDATE SET body_key=EXCLUDED.body_key,body_digest=EXCLUDED.body_digest,source_cursor=EXCLUDED.source_cursor,status_rank=EXCLUDED.status_rank WHERE fusion_group_execution_cards.state='active' AND (EXCLUDED.source_cursor>fusion_group_execution_cards.source_cursor OR (EXCLUDED.source_cursor=fusion_group_execution_cards.source_cursor AND EXCLUDED.status_rank>fusion_group_execution_cards.status_rank))`, v.ID, key, digest, sequence, rank)
		return err
	})
}

func (s postgresGroupExecutions) saveProgressCheckpoint(ctx context.Context, id string, reply imgateway.Reply, raw json.RawMessage) error {
	return s.progressWrite(ctx, id, func(tx pgx.Tx) error {
		digest := gc.Digest(raw)
		key := "org/group-progress/" + id + "/checkpoint/" + digest
		if _, err := s.bodies.Put(ctx, key, raw, "application/json"); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE fusion_group_execution_cards SET checkpoint_key=$4,checkpoint_digest=$5 WHERE execution_id=$1 AND state='active' AND lease_token=$2 AND revision=$3 AND lease_until>clock_timestamp()`, id, reply.LeaseToken, reply.Revision, key, digest)
		if err == nil && tag.RowsAffected() != 1 {
			return groups.ErrConflict
		}
		return err
	})
}

// slackProgressExecution 只给原 Slack 调用的最终答复绑定进度；Web 发起的群执行可使用
// 默认 Slack 投递渠道，但从未创建过 Slack 进度。
func (s postgresGroupExecutions) slackProgressExecution(ctx context.Context, v groupExecutionIntent, channel *groups.Channel) (string, error) {
	if channel == nil || channel.Provider != "slack" {
		return "", nil
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM fusion_group_invocations
		WHERE group_id=$1 AND topic_id=$2 AND message_id=$3 AND owner_id=$4 AND employee_id=$5
		  AND provider='slack' AND installation_id=$6 AND source->>'ExternalGroupID'=$7)`,
		v.GroupID, v.TopicID, v.MessageID, v.OwnerID, v.EmployeeID, channel.InstallationID, channel.ExternalGroupID).Scan(&exists)
	if err != nil || !exists {
		return "", err
	}
	return v.ID, nil
}
