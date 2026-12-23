package interaction

import (
	"context"
	"encoding/json"
	"errors"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	core "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

// ResolveActor 必须重新读取供应商身份映射与当前绑定，不可相信token或缓存的UserID。
type ResolveActor func(context.Context, imgateway.CardActionEvent, core.DeliveryTarget, string) (string, error)
type Actions struct {
	store   *MessageStore
	items   *core.ItemService
	resolve ResolveActor
	inbox   conversation.CardActionStore
}

func NewActions(store *MessageStore, items *core.ItemService, resolve ResolveActor, inbox conversation.CardActionStore) (*Actions, error) {
	if store == nil || items == nil || resolve == nil || inbox == nil {
		return nil, core.ErrInvalid
	}
	return &Actions{store, items, resolve, inbox}, nil
}

type actionBinding struct {
	workspace, item, version, action, actor, message, currentVersion, operation string
	revision, currentRevision                                                   int64
	reason, confirmed                                                           bool
	target                                                                      core.DeliveryTarget
	external                                                                    string
}

func (s *MessageStore) action(ctx context.Context, hash string) (actionBinding, error) {
	var b actionBinding
	var target []byte
	err := s.pool.QueryRow(ctx, `SELECT m.workspace_id,a.item_id,a.request_version,a.action_id,a.actor_user_id,m.id,m.request_version,a.operation_id,a.requires_reason,m.confirmed,m.target,m.external_message_id,a.revision,m.revision FROM channel_interaction_actions a JOIN channel_interaction_messages m ON m.id=a.message_id WHERE a.token_hash=$1`, hash).Scan(&b.workspace, &b.item, &b.version, &b.action, &b.actor, &b.message, &b.currentVersion, &b.operation, &b.reason, &b.confirmed, &target, &b.external, &b.revision, &b.currentRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, imgateway.ErrNotFound
	}
	if err != nil {
		return b, err
	}
	err = json.Unmarshal(target, &b.target)
	return b, err
}
func (a *Actions) authorize(ctx context.Context, e imgateway.CardActionEvent, hash string) (actionBinding, string, error) {
	b, err := a.store.action(ctx, hash)
	if err != nil {
		return b, "", err
	}
	if !b.confirmed || b.external == "" {
		return b, "", core.ErrUnavailable
	}
	if b.external != e.ExternalMessageID || b.target.Provider != e.Provider || b.target.TenantID != e.TenantID || b.target.ChatID != e.ExternalChatID {
		return b, "", imgateway.ErrForbidden
	}
	actor, err := a.resolve(ctx, e, b.target, b.workspace)
	if err != nil {
		return b, "", err
	}
	if actor == "" || actor != b.actor {
		return b, "", imgateway.ErrForbidden
	}
	if (b.version != b.currentVersion || b.revision != b.currentRevision) && b.operation == "" {
		return b, "", imgateway.ErrConflict
	}
	if b.reason && strings.TrimSpace(e.Action.Inputs["reason"]) == "" {
		return b, "", imgateway.ErrInvalid
	}
	// 在入队前进行来源资格检查；最终Submit仍重新校验业务版本及权限。
	if _, err = a.items.GetItem(ctx, core.Scope{WorkspaceID: b.workspace, ActorUserID: actor}, b.item); err != nil {
		return b, "", mapError(err)
	}
	return b, actor, nil
}
func (a *Actions) HandleCardAction(ctx context.Context, e imgateway.CardActionEvent) error {
	if !imgateway.ValidCardAction(e) || e.Action.ActionToken == "" {
		return imgateway.ErrInvalid
	}
	for key, value := range e.Action.Inputs {
		if key != "reason" || strings.ContainsRune(value, '\x00') {
			return imgateway.ErrInvalid
		}
	}
	hash := tokenHash(e.Action.ActionToken)
	_, actor, err := a.authorize(ctx, e, hash)
	if err != nil {
		return err
	}
	// inbox只保存hash；原token仅出现在受控渲染payload及供应商回调入口。
	e.Action.ActionToken = hash
	e.EventID = ""
	key := "interaction-action:" + tokenHash(strings.Join([]string{e.Provider, e.TenantID, actor, hash}, "\x00"))
	raw, _ := json.Marshal(e.Action)
	return a.inbox.EnqueueCardAction(ctx, conversation.CardActionJob{ID: key, ActorUserID: actor, Event: e}, tokenHash(string(raw)), time.Now().UTC())
}

// ExecuteQueued 由现有card inbox worker调用，completed仅表示转交公共Submit成功。
func (a *Actions) ExecuteQueued(ctx context.Context, job conversation.CardActionJob) error {
	b, actor, err := a.authorize(ctx, job.Event, job.Event.Action.ActionToken)
	if err != nil {
		return err
	}
	if actor != job.ActorUserID {
		return imgateway.ErrForbidden
	}
	receipt, err := a.items.SubmitDecision(ctx, core.Intent{Scope: core.Scope{WorkspaceID: b.workspace, ActorUserID: actor}, IdempotencyKey: job.ID, ItemID: b.item, RequestVersion: b.version, ActionID: b.action, Inputs: job.Event.Action.Inputs})
	if err != nil {
		return mapError(err)
	}
	_, err = a.store.pool.Exec(ctx, `UPDATE channel_interaction_actions SET operation_id=$2 WHERE token_hash=$1 AND (operation_id='' OR operation_id=$2)`, job.Event.Action.ActionToken, receipt.OperationID)
	return err
}
func mapError(err error) error {
	switch {
	case errors.Is(err, core.ErrForbidden):
		return imgateway.ErrForbidden
	case errors.Is(err, core.ErrInvalid):
		return imgateway.ErrInvalid
	case errors.Is(err, core.ErrConflict):
		return imgateway.ErrConflict
	case errors.Is(err, core.ErrNotFound):
		return imgateway.ErrNotFound
	default:
		return err
	}
}
