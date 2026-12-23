package botchannel

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// automationRouteTx 将话题参与关系与入站收据一起持久化，不能等回复时才登记。
func automationRouteTx(ctx context.Context, tx pgx.Tx, event Event, policy Policy, now time.Time) (Route, error) {
	root := event.ThreadID
	if root == "" {
		root = event.MessageID
	}
	if root == "" {
		return Route{}, ErrConflict
	}
	owner := event.SenderID
	if event.Group {
		owner = ""
	}
	var route Route
	err := tx.QueryRow(ctx, `INSERT INTO lark_bot_routes(provider,tenant_id,chat_id,root_id,owner_id,policy_revision,threaded,primary_route,created_at,updated_at,kind)
VALUES($1,$2,$3,$4,$5,$6,true,false,$7,$7,'automation') ON CONFLICT(provider,tenant_id,chat_id,root_id) DO UPDATE SET kind='automation',threaded=true,primary_route=false,updated_at=excluded.updated_at RETURNING root_id,threaded,kind`, event.Provider, event.TenantID, event.ChatID, root, owner, policy.Revision, now).Scan(&route.RootID, &route.Threaded, &route.Kind)
	route.ScopeID = route.RootID
	return route, err
}

func existingThreadRouteTx(ctx context.Context, tx pgx.Tx, event Event, policy Policy, now time.Time) (Route, error) {
	rootID := event.ThreadID

	var route Route
	err := tx.QueryRow(ctx, `SELECT root_id,threaded FROM lark_bot_routes WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND root_id=$4`, event.Provider, event.TenantID, event.ChatID, rootID).Scan(&route.RootID, &route.Threaded)
	if errors.Is(err, pgx.ErrNoRows) {
		// 新话题中的显式调用也登记参与关系，后续未 @ 的续问才能命中。
		_, err = tx.Exec(ctx, `INSERT INTO lark_bot_routes(provider,tenant_id,chat_id,root_id,owner_id,policy_revision,threaded,primary_route,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,true,false,$7,$7) ON CONFLICT DO NOTHING`, event.Provider, event.TenantID, event.ChatID, rootID, event.SenderID, policy.Revision, now)
		if err != nil {
			return Route{}, fmt.Errorf("create existing thread route for enqueue: %w", err)
		}
		err = tx.QueryRow(ctx, `SELECT root_id,threaded FROM lark_bot_routes WHERE provider=$1 AND tenant_id=$2 AND chat_id=$3 AND root_id=$4`, event.Provider, event.TenantID, event.ChatID, rootID).Scan(&route.RootID, &route.Threaded)
	}
	if err != nil {
		return Route{}, fmt.Errorf("load bot route for enqueue: %w", err)
	}
	route.ScopeID = route.RootID
	return route, nil
}
