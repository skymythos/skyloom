package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

type ConnectorWebhookSettingsLookup interface {
	WebhookSettings(context.Context, string) (ConnectorWebhookSettings, error)
}

// 内容冲突是终态；回滚整个扇出后只标记原始事件，避免毒消息阻塞后续队列。
func (q *EventQueue) routeGlobalConnectorWithSavepoint(ctx context.Context, tx pgx.Tx, e automation.Event) (bool, error) {
	if _, err := tx.Exec(ctx, "SAVEPOINT connector_fanout"); err != nil {
		return false, err
	}
	claimed, err := q.routeGlobalConnectorEvent(ctx, tx, e)
	if !errors.Is(err, ErrConflict) {
		return claimed, err
	}
	if _, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT connector_fanout"); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE cowork_events SET status='conflict' WHERE workspace_id=$1 AND source=$2 AND id=$3`, e.WorkspaceID, e.Source, e.ID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// routeGlobalConnectorEvent 在锁住原始入站行的事务内冻结全部匹配订阅，
// 写入目标工作区事件与路由后才提交；进程中断不会留下部分扇出。
func (q *EventQueue) routeGlobalConnectorEvent(ctx context.Context, tx pgx.Tx, e automation.Event) (bool, error) {
	if !strings.HasPrefix(e.Source, ConnectorEventSourcePrefix) {
		return false, ErrInvalid
	}
	rows, err := tx.Query(ctx, `SELECT s.body FROM cowork_event_subscriptions s WHERE s.body->>'enabled'='true' AND s.body->>'source'=$1 AND s.body->>'type'=$2 AND (COALESCE(s.body->>'subject','')='' OR s.body->>'subject'=$3 OR ($1 LIKE 'connector:github:%' AND lower(s.body->>'subject')=lower($3))) AND NOT EXISTS(SELECT 1 FROM cowork_dag_definitions d WHERE d.workspace_id=s.workspace_id AND d.id=s.body->>'definitionId' AND (d.paused OR d.deleted_at IS NOT NULL)) ORDER BY s.workspace_id,s.id`, e.Source, e.Type, e.Subject)
	if err != nil {
		return false, err
	}
	targets, err := listJSON[automation.Subscription](rows)
	if err != nil {
		return false, err
	}
	matched, err := fanoutConnectorTargets(ctx, tx, e, targets)
	if err != nil {
		return false, err
	}
	status := "routed"
	if matched == 0 {
		status = "unmatched"
	}
	if _, err = tx.Exec(ctx, `UPDATE cowork_events SET status=$4 WHERE workspace_id=$1 AND source=$2 AND id=$3`, e.WorkspaceID, e.Source, e.ID, status); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func fanoutConnectorTargets(ctx context.Context, tx pgx.Tx, e automation.Event, targets []automation.Subscription) (int, error) {
	matched := 0
	workspaces := map[string]bool{}
	for _, s := range targets {
		if !routable(e) || !matchesEventFilters(e, s.Filters) || s.WorkspaceID == GlobalConnectorEventScope {
			continue
		}
		bound, err := connectorSubscriptionBound(ctx, tx, s)
		if err != nil {
			return 0, err
		}
		if !bound {
			continue
		}
		if !workspaces[s.WorkspaceID] {
			if err = materializeConnectorEvent(ctx, tx, e, s.WorkspaceID); err != nil {
				return 0, err
			}
			workspaces[s.WorkspaceID] = true
		}
		if err = insertEventRoute(ctx, tx, s.WorkspaceID, e, s); err != nil {
			return 0, err
		}
		matched++
	}
	return matched, nil
}

func materializeConnectorEvent(ctx context.Context, tx pgx.Tx, e automation.Event, workspace string) error {
	e.WorkspaceID = workspace
	digestEvent := e
	digestEvent.ReceivedAt = time.Time{}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cowork_events(workspace_id,source,id,digest,body,status) VALUES($1,$2,$3,$4,$5,'routed') ON CONFLICT DO NOTHING`, e.WorkspaceID, e.Source, e.ID, hashValue(digestEvent), raw)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("%w: connector event workspace collision", ErrConflict)
	}
	return nil
}

func insertEventRoute(ctx context.Context, tx pgx.Tx, workspace string, e automation.Event, s automation.Subscription) error {
	id := "route-" + hashValue([]any{e.Source, e.ID, s.ID, s.Generation})
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cowork_event_routes(workspace_id,id,event_source,event_id,subscription_id,target) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, workspace, id, e.Source, e.ID, s.ID, raw)
	return err
}

func matchesEventFilters(e automation.Event, f *automation.EventFilters) bool {
	if f == nil {
		return true
	}
	if f.Branch != "" {
		key := "branch"
		if strings.HasPrefix(e.Type, "github.pull_request.") {
			key = "base_branch"
		}
		if strings.HasPrefix(e.Type, "github.workflow_run.") {
			key = "head_branch"
		}
		if e.Data[key] != f.Branch {
			return false
		}
	}
	if f.Label != "" {
		// JSON 字符串保留标签边界，避免含逗号的标签被误拆。
		raw, _ := e.Data["labels_json"].(string)
		var labels []string
		if json.Unmarshal([]byte(raw), &labels) != nil {
			return false
		}
		return slices.Contains(labels, f.Label)
	}
	return true
}

// 仅核对已绑定的工作资料，不发起额外 Git 权限查询。
func validateEventRepository(def automation.Definition) error {
	t := def.Trigger
	if t == nil || t.Kind != automation.TriggerEvent {
		return nil
	}
	github := false
	for _, eventType := range t.EventTypes {
		github = github || strings.HasPrefix(eventType, "github.")
	}
	if !github {
		return nil
	}
	return validateConnectorSubscriptionRepository(def, automation.Subscription{Source: ConnectorEventSource("github", t.ConnectorID), Subject: t.Subject})
}
