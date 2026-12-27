package interaction

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	core "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_messages.sql
var messagesMigration string

// MessageStore 以同一事务保存pending消息及token集合，供应商确认前不允许动作。
type MessageStore struct{ pool *pgxpool.Pool }

func NewMessageStore(pool *pgxpool.Pool) (*MessageStore, error) {
	if pool == nil {
		return nil, core.ErrInvalid
	}
	return &MessageStore{pool}, nil
}
func (s *MessageStore) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, messagesMigration)
	return err
}
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// PrepareReply 重放同revision复用原token；不同revision只在事务提交后对供应商可见。
func (s *MessageStore) PrepareReply(ctx context.Context, d core.NotificationDelivery, item core.Item) (imgateway.Reply, error) {
	if d.ID == "" || d.LeaseToken == "" || d.Target.Channel == "web" || d.Target.Provider != d.Target.Channel || item.ItemID != d.Event.ItemID || item.WorkspaceID != d.Event.WorkspaceID {
		return imgateway.Reply{}, core.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return imgateway.Reply{}, err
	}
	defer tx.Rollback(ctx)
	var currentID string
	if err = tx.QueryRow(ctx, `SELECT id FROM interaction_notification_deliveries WHERE id=$1 AND lease_token=$2 AND lease_until>now() AND state='sending' FOR UPDATE`, d.ID, d.LeaseToken).Scan(&currentID); errors.Is(err, pgx.ErrNoRows) {
		return imgateway.Reply{}, core.ErrLeaseLost
	} else if err != nil {
		return imgateway.Reply{}, err
	}
	// advisory锁只负责同消息首次INSERT竞争；现有行与供应商状态仍按lease校验。
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, d.ID); err != nil {
		return imgateway.Reply{}, err
	}
	var revision int64
	var viewRaw, delivery []byte
	var externalID string
	err = tx.QueryRow(ctx, `SELECT revision,view,delivery,external_message_id FROM channel_interaction_messages WHERE id=$1 FOR UPDATE`, d.ID).Scan(&revision, &viewRaw, &delivery, &externalID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return imgateway.Reply{}, err
	}
	if revision > d.Event.Revision {
		return imgateway.Reply{}, core.ErrConflict
	}
	if revision != d.Event.Revision {
		view := imgateway.InteractionView{Title: item.Title, State: item.State, Result: itemSummary(item), Actions: []imgateway.InteractionButton{}}
		type tokenAction struct {
			hash, action string
			reason       bool
		}
		tokens := []tokenAction{}
		for _, a := range item.Actions {
			raw := make([]byte, 32)
			if _, err = rand.Read(raw); err != nil {
				return imgateway.Reply{}, err
			}
			token := hex.EncodeToString(raw)
			view.Actions = append(view.Actions, imgateway.InteractionButton{Label: a.Label, ActionToken: token, RequiresReason: a.RequiresReason})
			tokens = append(tokens, tokenAction{tokenHash(token), a.ActionID, a.RequiresReason})
		}
		viewRaw, err = json.Marshal(view)
		if err != nil {
			return imgateway.Reply{}, err
		}
		target, _ := json.Marshal(d.Target)
		_, err = tx.Exec(ctx, `INSERT INTO channel_interaction_messages(id,workspace_id,item_id,request_version,revision,target,view,lease_token) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(id) DO UPDATE SET request_version=EXCLUDED.request_version,revision=EXCLUDED.revision,view=EXCLUDED.view,lease_token=EXCLUDED.lease_token,confirmed=false`, d.ID, item.WorkspaceID, item.ItemID, item.RequestVersion, d.Event.Revision, target, viewRaw, d.LeaseToken)
		if err != nil {
			return imgateway.Reply{}, err
		}
		for _, a := range tokens {
			_, err = tx.Exec(ctx, `INSERT INTO channel_interaction_actions(token_hash,message_id,item_id,request_version,action_id,actor_user_id,requires_reason,revision) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, a.hash, d.ID, item.ItemID, item.RequestVersion, a.action, d.Target.UserID, a.reason, d.Event.Revision)
			if err != nil {
				return imgateway.Reply{}, err
			}
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE channel_interaction_messages SET lease_token=$2 WHERE id=$1`, d.ID, d.LeaseToken)
		if err != nil {
			return imgateway.Reply{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return imgateway.Reply{}, err
	}
	var view imgateway.InteractionView
	if err = json.Unmarshal(viewRaw, &view); err != nil {
		return imgateway.Reply{}, err
	}
	return imgateway.Reply{ID: d.ID, Provider: d.Target.Provider, TenantID: d.Target.TenantID, ChatID: d.Target.ChatID, ChatType: imgateway.ChatTypeDirect, Revision: d.Event.Revision, LeaseToken: d.LeaseToken, Delivery: delivery, ExternalMessageID: externalID, Text: d.Event.Detail, Interaction: &view}, nil
}

// SaveReplyDelivery 保存不透明供应商检查点；只有供应商返回消息ID才确认绑定。
func (s *MessageStore) SaveReplyDelivery(ctx context.Context, r imgateway.Reply, delivery json.RawMessage) error {
	if !json.Valid(delivery) {
		return core.ErrInvalid
	}
	tag, err := s.pool.Exec(ctx, `UPDATE channel_interaction_messages m SET delivery=$4,external_message_id=CASE WHEN $5<>'' THEN $5 ELSE external_message_id END,confirmed=false WHERE id=$1 AND lease_token=$2 AND revision=$3 AND EXISTS(SELECT 1 FROM interaction_notification_deliveries d WHERE d.id=m.id AND d.lease_token=$2 AND d.lease_until>now() AND d.state='sending')`, r.ID, r.LeaseToken, r.Revision, delivery, r.ExternalMessageID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return core.ErrLeaseLost
	}
	return nil
}
func (s *MessageStore) Receipt(ctx context.Context, id string) (json.RawMessage, error) {
	var externalID string
	err := s.pool.QueryRow(ctx, `SELECT external_message_id FROM channel_interaction_messages WHERE id=$1 AND confirmed=true AND external_message_id<>''`, id).Scan(&externalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, core.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"externalMessageId": externalID})
}

// ExternalSender 复用插件CardKit持久检查点，消息回执来自MessageStore而非Send返回值。
type ExternalSender struct {
	Store  *MessageStore
	Items  *core.ItemService
	Sender imgateway.ReplySender
}

func (ExternalSender) ReplaySafe() bool { return false }
func (s ExternalSender) SendNotification(ctx context.Context, d core.NotificationDelivery) (json.RawMessage, error) {
	if s.Store == nil || s.Items == nil || s.Sender == nil || d.Target.DestinationKind != "direct_message" {
		return nil, core.ErrDeliveryNotSent
	}
	item, err := s.Items.GetItem(ctx, core.Scope{WorkspaceID: d.Event.WorkspaceID, ActorUserID: d.Target.UserID}, d.Event.ItemID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrDeliveryNotSent, err)
	}
	reply, err := s.Store.PrepareReply(ctx, d, item)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrDeliveryNotSent, err)
	}
	if err = s.Sender.SendBotReply(ctx, reply); err != nil {
		return nil, err
	}
	tag, err := s.Store.pool.Exec(ctx, `UPDATE channel_interaction_messages m SET confirmed=true WHERE id=$1 AND lease_token=$2 AND revision=$3 AND external_message_id<>'' AND EXISTS(SELECT 1 FROM interaction_notification_deliveries d WHERE d.id=m.id AND d.lease_token=$2 AND d.lease_until>now() AND d.state='sending')`, reply.ID, reply.LeaseToken, reply.Revision)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, core.ErrLeaseLost
	}
	return s.Store.Receipt(ctx, d.ID)
}

// ReplyDeliveryRouter 保留旧Bot回复存储，只把已持久注册的新事项消息交给MessageStore。
type ReplyDeliveryRouter struct {
	Interactions *MessageStore
	Fallback     imgateway.ReplyDeliveryStore
}

func (r ReplyDeliveryRouter) SaveReplyDelivery(ctx context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	if r.Interactions == nil || r.Fallback == nil {
		return core.ErrUnavailable
	}
	var found bool
	if err := r.Interactions.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM channel_interaction_messages WHERE id=$1)`, reply.ID).Scan(&found); err != nil {
		return err
	}
	if found {
		return r.Interactions.SaveReplyDelivery(ctx, reply, raw)
	}
	return r.Fallback.SaveReplyDelivery(ctx, reply, raw)
}

func (s ExternalSender) ReconcileNotification(ctx context.Context, d core.NotificationDelivery) (json.RawMessage, bool, error) {
	if s.Store == nil {
		return nil, false, core.ErrUnavailable
	}
	var externalID string
	err := s.Store.pool.QueryRow(ctx, `SELECT external_message_id FROM channel_interaction_messages WHERE id=$1 AND revision=$2 AND confirmed=true AND external_message_id<>''`, d.ID, d.Event.Revision).Scan(&externalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	raw, err := json.Marshal(map[string]string{"externalMessageId": externalID})
	return raw, err == nil, err
}
