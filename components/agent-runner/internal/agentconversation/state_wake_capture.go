package agentconversation

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
)

const wakeCaptureTable = "session_journal_wakes"

// initStateWakes 的事务暂存表不进入权威 journal；提交前清空，回滚同时撤销暂存变化。
// 目录仅由真实 local_state_versions 变化唤醒，因此正文 token 不唤醒目录读取。
func (s *Store) initStateWakes(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+wakeCaptureTable+`(kind TEXT NOT NULL,scope TEXT NOT NULL,PRIMARY KEY(kind,scope)); DELETE FROM `+wakeCaptureTable); err != nil {
		return err
	}
	for _, rule := range []struct{ table, kind, scope string }{
		{"events", "events", "conversation"}, {"conversations", "events", "id"}, {"local_state_versions", "state", "workspace"},
	} {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			row := "NEW"
			if operation == "DELETE" {
				row = "OLD"
			}
			// #nosec G201 -- 表名、列名、操作与通知种类全部来自本函数固定规则，不含调用方输入。
			query := fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS scoped_wake_%s_%s AFTER %s ON %s BEGIN INSERT INTO %s(kind,scope) VALUES('%s',%s.%s) ON CONFLICT DO NOTHING; END`, rule.table, operation, operation, rule.table, wakeCaptureTable, rule.kind, row, rule.scope)
			if _, err := s.db.ExecContext(ctx, query); err != nil {
				return err
			}
		}
	}
	return nil
}

func collectStateWakes(ctx context.Context, conn driver.Conn) ([]wakeScope, error) {
	rows, err := driverQuery(ctx, conn, `SELECT kind,scope FROM `+wakeCaptureTable, nil)
	if err != nil {
		return nil, err
	}
	var result []wakeScope
	values := make([]driver.Value, 2)
	for {
		err = rows.Next(values)
		if err != nil {
			break
		}
		kind, kindOK := values[0].(string)
		id, idOK := values[1].(string)
		if !kindOK || !idOK {
			_ = rows.Close()
			return nil, ErrInvalid
		}
		result = append(result, wakeScope{kind, id})
	}
	closeErr := rows.Close()
	if !errors.Is(err, io.EOF) {
		return nil, errors.Join(err, closeErr)
	}
	if closeErr != nil {
		return nil, closeErr
	}
	_, err = driverExec(ctx, conn, `DELETE FROM `+wakeCaptureTable, nil)
	return result, err
}

func commitStateJournaled(ctx context.Context, tx driver.Tx, conn driver.Conn, journal *sessionjournal.Journal, binding *journalBinding, wake *stateChangeWake) error {
	scopes, err := collectStateWakes(ctx, conn)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if err = commitJournaled(ctx, tx, conn, journal, binding); err != nil {
		return err
	}
	wake.signalScopes(scopes)
	return nil
}
