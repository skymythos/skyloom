package agentsservice

import (
	"context"
	"encoding/json"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const messagePlanSchema = `CREATE TABLE IF NOT EXISTS cowork_message_plans(id text PRIMARY KEY, body jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT now());`

func (s PostgresStore) SaveMessagePlan(ctx context.Context, p MessagePlan) (MessagePlan, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO cowork_message_plans(id,body) VALUES($1,$2) ON CONFLICT DO NOTHING`, p.ID, raw)
	if err != nil {
		return p, err
	}
	return s.GetMessagePlan(ctx, p.ID)
}
func (s PostgresStore) GetMessagePlan(ctx context.Context, id string) (MessagePlan, error) {
	return readJSON[MessagePlan](s.Pool.QueryRow(ctx, `SELECT body FROM cowork_message_plans WHERE id=$1`, id))
}
func (s PostgresStore) ClaimMessagePlan(ctx context.Context, id, user string, origin *automation.MessageOrigin) (MessagePlan, error) {
	raw, err := json.Marshal(origin)
	if err != nil {
		return MessagePlan{}, err
	}
	return readJSON[MessagePlan](s.Pool.QueryRow(ctx, `UPDATE cowork_message_plans SET body=CASE WHEN COALESCE(body->>'submittedBy','')='' THEN body||jsonb_build_object('submittedBy',$2::text,'submittedOrigin',$3::jsonb) ELSE body END WHERE id=$1 RETURNING body`, id, user, raw))
}
