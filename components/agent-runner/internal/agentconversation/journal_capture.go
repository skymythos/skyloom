package agentconversation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// journalPayload 是写入 sessionjournal 的不透明 JSON 记录。
// baseline/txn 的 part/last 允许同一事务或同一快照跨多条记录加载，重放按组原子应用。
type journalPayload struct {
	Version    int                  `json:"v"`
	Kind       string               `json:"kind"`
	Txn        string               `json:"txn,omitempty"`
	Baseline   string               `json:"baseline,omitempty"`
	Owner      string               `json:"owner,omitempty"`
	Generation string               `json:"generation,omitempty"`
	Schema     string               `json:"schema,omitempty"`
	Part       int                  `json:"part"`
	Last       bool                 `json:"last"`
	Reset      bool                 `json:"reset,omitempty"`
	Changes    []journalChange      `json:"changes,omitempty"`
	Rows       []journalBaselineRow `json:"rows,omitempty"`
	Sequences  []journalSequence    `json:"sequences,omitempty"`
}

// journalSequence 记录 AUTOINCREMENT 表的高水位。sqlite_sequence 不在业务表列表中，
// 且不能安装触发器；删除最大 cursor 后只靠现存行推导会让重建后的游标倒退。
type journalSequence struct {
	Table string `json:"table"`
	Seq   int64  `json:"seq"`
}

type journalChange struct {
	Table string          `json:"table"`
	Op    string          `json:"op"`
	PK    json.RawMessage `json:"pk"`
	Row   json.RawMessage `json:"row,omitempty"`
}

type journalBaselineRow struct {
	Table string          `json:"table"`
	PK    json.RawMessage `json:"pk"`
	Row   json.RawMessage `json:"row"`
}

type journalPK struct {
	Column string          `json:"c"`
	Type   string          `json:"t"`
	Value  json.RawMessage `json:"v,omitempty"`
}

type journalValue struct {
	Type  string          `json:"t"`
	Value json.RawMessage `json:"v,omitempty"`
}

type journalColumn struct {
	Name string
	Type string
	PK   int
}

type journalTable struct {
	Name     string
	Columns  []journalColumn
	PK       []string
	HasRowID bool
}

func loadJournalTables(ctx context.Context, q queryer) ([]journalTable, error) {
	rows, err := q.QueryContext(ctx, `SELECT name,sql FROM sqlite_master
		WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'session_journal_%'
		ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var names []string
	withoutRowID := map[string]bool{}
	for rows.Next() {
		var name string
		var ddl sql.NullString
		if err = rows.Scan(&name, &ddl); err != nil {
			return nil, err
		}
		names = append(names, name)
		withoutRowID[name] = strings.Contains(strings.ToUpper(ddl.String), "WITHOUT ROWID")
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	tables := make([]journalTable, 0, len(names))
	for _, name := range names {
		table, err := loadJournalTable(ctx, q, name, withoutRowID[name])
		if err != nil {
			return nil, err
		}
		tables = append(tables, table)
	}
	return tables, nil
}

func loadJournalTable(ctx context.Context, q queryer, name string, withoutRowID bool) (journalTable, error) {
	rows, err := q.QueryContext(ctx, `SELECT name,type,pk FROM pragma_table_info(?) ORDER BY cid`, name)
	if err != nil {
		return journalTable{}, err
	}
	defer func() { _ = rows.Close() }()
	table := journalTable{Name: name}
	type pkColumn struct {
		name string
		at   int
	}
	var pk []pkColumn
	for rows.Next() {
		var column journalColumn
		if err = rows.Scan(&column.Name, &column.Type, &column.PK); err != nil {
			return journalTable{}, err
		}
		table.Columns = append(table.Columns, column)
		if column.PK > 0 {
			pk = append(pk, pkColumn{name: column.Name, at: column.PK})
		}
	}
	if err = rows.Err(); err != nil {
		return journalTable{}, err
	}
	sort.Slice(pk, func(i, j int) bool { return pk[i].at < pk[j].at })
	for _, column := range pk {
		table.PK = append(table.PK, column.name)
	}
	if len(table.PK) == 0 {
		if withoutRowID {
			return journalTable{}, fmt.Errorf("%w: table %s has no primary key", ErrInvalid, name)
		}
		table.HasRowID = true
	}
	return table, nil
}

func ensureJournalCaptureSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+journalChangesTable+`(
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		tbl TEXT NOT NULL,
		op TEXT NOT NULL,
		key TEXT NOT NULL,
		doc TEXT NOT NULL)`)
	return err
}

func clearJournalChanges(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM `+journalChangesTable); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM sqlite_sequence WHERE name=?`, journalChangesTable)
	return err
}

func dropCaptureTriggers(ctx context.Context, db *sql.DB) error {
	return dropJournalTriggers(ctx, db, `SELECT name FROM sqlite_master
		WHERE type='trigger' AND name LIKE 'session_journal_capture_%'`)
}

func dropAllTriggers(ctx context.Context, db *sql.DB) error {
	return dropJournalTriggers(ctx, db, `SELECT name FROM sqlite_master WHERE type='trigger'`)
}

func dropJournalTriggers(ctx context.Context, db *sql.DB, query string) error {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return err
		}
		names = append(names, name)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, name := range names {
		if _, err = db.ExecContext(ctx, `DROP TRIGGER IF EXISTS `+quoteSQLIdent(name)); err != nil {
			return err
		}
	}
	return nil
}

func installCaptureTriggers(ctx context.Context, db *sql.DB) error {
	tables, err := loadJournalTables(ctx, db)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS `+journalChangesTable+`(
		seq INTEGER PRIMARY KEY AUTOINCREMENT,
		tbl TEXT NOT NULL,
		op TEXT NOT NULL,
		key TEXT NOT NULL,
		doc TEXT NOT NULL)`); err != nil {
		return err
	}
	for _, table := range tables {
		for _, statement := range captureTriggerStatements(table) {
			if _, err = tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func captureTriggerStatements(table journalTable) []string {
	literal := sqlTextLiteral(table.Name)
	insert := fmt.Sprintf(`CREATE TRIGGER %s AFTER INSERT ON %s BEGIN
		INSERT INTO %s(tbl,op,key,doc) VALUES(%s,'upsert',%s,%s);
	END`, quoteSQLIdent("session_journal_capture_insert_"+table.Name), quoteSQLIdent(table.Name),
		quoteSQLIdent(journalChangesTable), literal, captureKey("NEW", table), captureRow("NEW", table))
	body := fmt.Sprintf(`INSERT INTO %s(tbl,op,key,doc) VALUES(%s,'upsert',%s,%s);`,
		quoteSQLIdent(journalChangesTable), literal, captureKey("NEW", table), captureRow("NEW", table))
	if changed := captureKeyChanged(table); changed != "" {
		body = fmt.Sprintf(`INSERT INTO %s(tbl,op,key,doc) SELECT %s,'delete',%s,'{}' WHERE %s;
			%s`, quoteSQLIdent(journalChangesTable), literal, captureKey("OLD", table), changed, body)
	}
	update := fmt.Sprintf(`CREATE TRIGGER %s AFTER UPDATE ON %s BEGIN %s END`,
		quoteSQLIdent("session_journal_capture_update_"+table.Name), quoteSQLIdent(table.Name), body)
	deleted := fmt.Sprintf(`CREATE TRIGGER %s AFTER DELETE ON %s BEGIN
		INSERT INTO %s(tbl,op,key,doc) VALUES(%s,'delete',%s,'{}');
	END`, quoteSQLIdent("session_journal_capture_delete_"+table.Name), quoteSQLIdent(table.Name),
		quoteSQLIdent(journalChangesTable), literal, captureKey("OLD", table))
	return []string{insert, update, deleted}
}

func captureKeyChanged(table journalTable) string {
	var parts []string
	for _, column := range table.PK {
		parts = append(parts, fmt.Sprintf("OLD.%s IS NOT NEW.%s", quoteSQLIdent(column), quoteSQLIdent(column)))
	}
	if table.HasRowID {
		parts = append(parts, "OLD.rowid IS NOT NEW.rowid")
	}
	return strings.Join(parts, " OR ")
}

func captureKey(prefix string, table journalTable) string {
	if table.HasRowID {
		return fmt.Sprintf(`json_array(json_object('c','rowid','t','integer','v',%s.rowid))`, prefix)
	}
	parts := make([]string, 0, len(table.PK))
	for _, column := range table.PK {
		parts = append(parts, fmt.Sprintf(`json_object('c',%s,'t',typeof(%s.%s),'v',%s)`,
			sqlTextLiteral(column), prefix, quoteSQLIdent(column), captureValueSQL(prefix, column)))
	}
	return "json_array(" + strings.Join(parts, ",") + ")"
}

func captureRow(prefix string, table journalTable) string {
	parts := make([]string, 0, len(table.Columns)+1)
	for _, column := range table.Columns {
		parts = append(parts, fmt.Sprintf("%s,%s", sqlTextLiteral(column.Name), captureValue(prefix, column.Name)))
	}
	if table.HasRowID {
		parts = append(parts, "'rowid',json_object('t','integer','v',"+prefix+".rowid)")
	}
	return "json_object(" + strings.Join(parts, ",") + ")"
}

func captureValue(prefix, column string) string {
	value := fmt.Sprintf("%s.%s", prefix, quoteSQLIdent(column))
	return fmt.Sprintf(`json_object('t',typeof(%s),'v',%s)`, value, captureValueSQL(prefix, column))
}

// captureValueSQL 保留 SQLite 存储类型，同时用拼接清除 text 的 JSON subtype。
// json_set 的返回值可能携带该 subtype，直接交给 json_object 会被嵌成对象而不是文本。
func captureValueSQL(prefix, column string) string {
	value := fmt.Sprintf("%s.%s", prefix, quoteSQLIdent(column))
	return fmt.Sprintf(`CASE typeof(%s) WHEN 'blob' THEN hex(%s) WHEN 'text' THEN %s||'' ELSE %s END`, value, value, value, value)
}

func quoteSQLIdent(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func sqlTextLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func newJournalID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// collectJournalPayloads 读取本事务由触发器验证过的行事实并清空捕获表。
// 函数只在 driver 提交边界、持有该连接事务时调用；其他事务不可见。
func collectJournalPayloads(ctx context.Context, conn driver.Conn) ([][]byte, error) {
	changes, err := readJournalChanges(ctx, conn)
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, nil
	}
	sequences, err := collectJournalSequences(ctx, conn)
	if err != nil {
		return nil, err
	}
	if err = clearJournalChangesConn(ctx, conn); err != nil {
		return nil, err
	}
	return encodeJournalChanges(changes, sequences)
}

func readJournalChanges(ctx context.Context, conn driver.Conn) ([]journalChange, error) {
	q, ok := conn.(driver.QueryerContext)
	if !ok {
		return nil, fmt.Errorf("%w: driver cannot query journal changes", ErrUnavailable)
	}
	rows, err := q.QueryContext(ctx, `SELECT tbl,op,key,doc FROM `+journalChangesTable+` ORDER BY seq`, nil)
	if err != nil {
		return nil, err
	}
	var changes []journalChange
	for {
		values := make([]driver.Value, 4)
		if err = rows.Next(values); err != nil {
			break
		}
		change := journalChange{Table: driverString(values[0]), Op: driverString(values[1])}
		change.PK = append(json.RawMessage(nil), []byte(driverString(values[2]))...)
		change.Row = append(json.RawMessage(nil), []byte(driverString(values[3]))...)
		changes = append(changes, change)
	}
	closeErr := rows.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return changes, nil
}

func clearJournalChangesConn(ctx context.Context, conn driver.Conn) error {
	ex, ok := conn.(driver.ExecerContext)
	if !ok {
		return fmt.Errorf("%w: driver cannot clear journal changes", ErrUnavailable)
	}
	_, err := ex.ExecContext(ctx, `DELETE FROM `+journalChangesTable, nil)
	return err
}

// collectJournalSequences 在提交边界读取 AUTOINCREMENT 高水位；该值不能靠触发器捕获。
func collectJournalSequences(ctx context.Context, conn driver.Conn) ([]journalSequence, error) {
	q, ok := conn.(driver.QueryerContext)
	if !ok {
		return nil, fmt.Errorf("%w: driver cannot query journal sequences", ErrUnavailable)
	}
	rows, err := q.QueryContext(ctx, `SELECT name,seq FROM sqlite_sequence WHERE name NOT LIKE 'session_journal_%' ORDER BY name`, nil)
	if err != nil {
		return nil, err
	}
	var sequences []journalSequence
	for {
		values := make([]driver.Value, 2)
		if err = rows.Next(values); err != nil {
			break
		}
		name, nameOK := values[0].(string)
		seq, seqOK := values[1].(int64)
		if nameOK && seqOK {
			sequences = append(sequences, journalSequence{Table: name, Seq: seq})
		}
	}
	closeErr := rows.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return sequences, nil
}

// driverRows 的 Next 返回 io.EOF，driver.EOF 只是兼容旧驱动；统一在这里判断。
func encodeJournalChanges(changes []journalChange, sequences []journalSequence) ([][]byte, error) {
	groups, err := groupJournalChanges(changes)
	if err != nil {
		return nil, err
	}
	txn, err := newJournalID()
	if err != nil {
		return nil, err
	}
	payloads := make([][]byte, 0, len(groups))
	for part, group := range groups {
		payload := journalPayload{Version: journalPayloadVersion, Kind: "txn", Txn: txn,
			Part: part, Last: part == len(groups)-1, Changes: group}
		if payload.Last {
			payload.Sequences = sequences
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		if len(raw) > journalMaxPayloadBytes {
			return nil, fmt.Errorf("%w: journal transaction payload %d bytes", ErrUnavailable, len(raw))
		}
		payloads = append(payloads, raw)
	}
	return payloads, nil
}

func groupJournalChanges(changes []journalChange) ([][]journalChange, error) {
	var groups [][]journalChange
	var pending []journalChange
	pendingBytes := 0
	for _, change := range changes {
		raw, err := json.Marshal(change)
		if err != nil {
			return nil, err
		}
		if len(raw) > journalMaxPayloadBytes {
			return nil, fmt.Errorf("%w: journal row %s exceeds payload limit", ErrUnavailable, change.Table)
		}
		if pendingBytes+len(raw) > journalMaxPayloadBytes && len(pending) > 0 {
			groups = append(groups, pending)
			pending = nil
			pendingBytes = 0
		}
		pending = append(pending, change)
		pendingBytes += len(raw)
	}
	if len(pending) > 0 {
		groups = append(groups, pending)
	}
	return groups, nil
}

func driverString(value driver.Value) string {
	switch v := value.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}
