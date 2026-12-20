package agentconversation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"reflect"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var localStateTopics = [...]string{"chat.conversations", "chat.projects", "chat.roles", "chat.threads"}

// StateChanges 读取一个已授权 Workspace 的全部本地水位，不读取业务列表、不确认投递。
// 输入 workspace → 稳定 source epoch + 四个 topic；从未写入的 topic 返回 0。
// 非法 workspace → ErrInvalid；数据库故障原样返回，不能伪装为没有变化。
// 调用方拥有授权与 runtime generation fencing；Store 不签发运行代次。
func (s *Store) StateChanges(ctx context.Context, workspace string) (api.StateChangeSnapshot, error) {
	if !validID(workspace) {
		return api.StateChangeSnapshot{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.StateChangeSnapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()
	out := api.StateChangeSnapshot{WorkspaceID: workspace, Versions: make([]api.StateChangeVersion, 0, len(localStateTopics))}
	if err = tx.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key='state_source_epoch'`).Scan(&out.SourceEpoch); err != nil {
		return api.StateChangeSnapshot{}, err
	}
	for _, topic := range localStateTopics {
		var version uint64
		err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT version FROM local_state_versions WHERE workspace=? AND topic=?),0)`, workspace, topic).Scan(&version)
		if err != nil {
			return api.StateChangeSnapshot{}, err
		}
		out.Versions = append(out.Versions, api.StateChangeVersion{Topic: topic, Version: version})
	}
	return out, tx.Commit()
}

// WatchStateChanges 先注册提交唤醒再读取持久向量，防止快照与监听之间遗漏提交。
// 输入旧向量 → 变化后新向量；无变化最多等待 25 秒并正常返回当前向量；取消返回 ctx 错误。
// 唤醒允许合并和误报，必须重新比较数据库事实；重连无需依赖丢失的内存信号。
func (s *Store) WatchStateChanges(ctx context.Context, workspace string, after api.StateChangeSnapshot) (api.StateChangeSnapshot, error) {
	return s.watchStateChanges(ctx, workspace, after, 25*time.Second)
}

func (s *Store) watchStateChanges(ctx context.Context, workspace string, after api.StateChangeSnapshot, idleTimeout time.Duration) (api.StateChangeSnapshot, error) {
	timer := time.NewTimer(idleTimeout)
	defer timer.Stop()
	for {
		wake, release := s.stateChanges.subscribeScope(wakeScope{"state", workspace})
		current, err := s.StateChanges(ctx, workspace)
		if err != nil || current.SourceEpoch != after.SourceEpoch || current.WorkspaceID != after.WorkspaceID || !reflect.DeepEqual(current.Versions, after.Versions) {
			release()
			return current, err
		}
		select {
		case <-ctx.Done():
			release()
			return api.StateChangeSnapshot{}, ctx.Err()
		case <-timer.C:
			release()
			return s.StateChanges(ctx, workspace)
		case <-wake:
		}
		release()
	}
}

// initStateChanges 使用触发器将水位和既有业务写入绑在同一事务，避免后台/IM 写入口漏记。
// SQLite 只有一个写事务，watermark 不会越过另一事务的晚提交；回滚同时撤销水位。
// 初始化不迁移业务事实：存量数据由接管基线覆盖；此层没有“已送达”的内存假设。
func (s *Store) initStateChanges(ctx context.Context) error {
	epoch := make([]byte, 16)
	if _, err := rand.Read(epoch); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS local_state_versions (
		workspace TEXT NOT NULL, topic TEXT NOT NULL, version INTEGER NOT NULL CHECK(typeof(version)='integer' AND version>=0),
		PRIMARY KEY(workspace,topic));
		INSERT INTO metadata(key,value) VALUES('state_source_epoch',?) ON CONFLICT DO NOTHING`, hex.EncodeToString(epoch)); err != nil {
		return err
	}
	for _, rule := range stateChangeRules() {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err = tx.ExecContext(ctx, stateChangeTrigger(rule, operation)); err != nil {
				return fmt.Errorf("initialize local state changes: %w", err)
			}
		}
	}
	return tx.Commit()
}

type stateChangeRule struct {
	name, table, scope, condition string
	topics                        []string
}

// 水位只覆盖下面列出的投影事实；正文事件、消息和 token 不作为目录通知源。
// conversation.updatedAt 在每个 token 后也更新，因此只比较其余字段；运行态由 turns 捕获。
func stateChangeRules() []stateChangeRule {
	return []stateChangeRule{
		{"conversations", "conversations", "ROW.workspace", "NEW.deleted IS NOT OLD.deleted OR json_remove(NEW.document,'$.updatedAt') IS NOT json_remove(OLD.document,'$.updatedAt')", []string{"chat.conversations"}},
		{"projects", "projects", "ROW.workspace", "NEW.archived IS NOT OLD.archived OR NEW.document IS NOT OLD.document", []string{"chat.projects"}},
		{"threads", "project_threads", "ROW.workspace", "NEW.document IS NOT OLD.document OR NEW.state IS NOT OLD.state OR NEW.revision IS NOT OLD.revision", []string{"chat.threads"}},
		{"roles", "collaboration", "(SELECT workspace FROM conversations WHERE id=ROW.conversation)", "NEW.document IS NOT OLD.document", []string{"chat.roles"}},
		{"turn_status", "turns", "(SELECT workspace FROM conversations WHERE id=ROW.conversation)", "NEW.status IS NOT OLD.status", []string{"chat.conversations", "chat.threads"}},
		{"thread_source", "project_source_state", "(SELECT workspace FROM projects WHERE id=ROW.project)", "NEW.last_sequence IS NOT OLD.last_sequence", []string{"chat.threads"}},
	}
}

func stateChangeTrigger(rule stateChangeRule, operation string) string {
	row, condition := "NEW", ""
	if operation == "DELETE" {
		row = "OLD"
	}
	if operation == "UPDATE" {
		condition = " WHEN " + rule.condition
	}
	// 表名、topic 和表达式仅来自上面的静态注册表，不接受 RPC 或业务字段拼接 SQL。
	scope := strings.ReplaceAll(rule.scope, "ROW", row)
	var body strings.Builder
	for _, topic := range rule.topics {
		fmt.Fprintf(&body, `INSERT INTO local_state_versions(workspace,topic,version) SELECT %s,'%s',1 WHERE %s IS NOT NULL
			ON CONFLICT(workspace,topic) DO UPDATE SET version=version+1;`, scope, topic, scope)
	}
	return fmt.Sprintf("CREATE TRIGGER IF NOT EXISTS local_state_%s_%s AFTER %s ON %s%s BEGIN %s END", rule.name, operation, operation, rule.table, condition, body.String())
}
