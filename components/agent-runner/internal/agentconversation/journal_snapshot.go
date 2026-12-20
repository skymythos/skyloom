package agentconversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"
)

const journalRowIDColumn = "__session_journal_rowid__"

type baselineBuilder struct {
	owner      string
	generation string
	schema     string
	part       int
	rows       []journalBaselineRow
	rowsBytes  int
	payloads   [][]byte
	sequences  []journalSequence
}

func newBaselineBuilder(owner, generation, schema string) *baselineBuilder {
	return &baselineBuilder{owner: owner, generation: generation, schema: schema}
}

func (b *baselineBuilder) add(row journalBaselineRow) error {
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	if len(raw) > journalMaxPayloadBytes {
		return fmt.Errorf("%w: baseline row %s exceeds payload limit", ErrUnavailable, row.Table)
	}
	if len(b.rows) > 0 && (b.rowsBytes+len(raw) > journalMaxPayloadBytes || len(b.rows) >= journalMaxBaselineRows) {
		if err = b.flushPart(false); err != nil {
			return err
		}
	}
	b.rows = append(b.rows, row)
	b.rowsBytes += len(raw)
	return nil
}

func (b *baselineBuilder) flushPart(last bool) error {
	payload := journalPayload{
		Version: journalPayloadVersion, Kind: "baseline", Baseline: b.generation,
		Owner: b.owner, Generation: b.generation, Schema: b.schema,
		Part: b.part, Last: last, Reset: b.part == 0, Rows: b.rows,
	}
	if last {
		payload.Sequences = b.sequences
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(raw) > journalMaxPayloadBytes {
		return fmt.Errorf("%w: baseline part %d exceeds payload limit", ErrUnavailable, b.part)
	}
	b.part++
	b.rows = nil
	b.rowsBytes = 0
	b.payloads = append(b.payloads, raw)
	return nil
}

// finish 保证至少存在一个 last 分片；空库也会生成可重放的完整基线。
func (b *baselineBuilder) finish(sequences []journalSequence) ([][]byte, error) {
	b.sequences = sequences
	if err := b.flushPart(true); err != nil {
		return nil, err
	}
	return b.payloads, nil
}

func journalSchemaFingerprint(tables []journalTable) string {
	hash := sha256.New()
	for _, table := range tables {
		_, _ = fmt.Fprintf(hash, "table:%s;rowid:%t;pk:%v;", table.Name, table.HasRowID, table.PK)
		columns := append([]journalColumn(nil), table.Columns...)
		sort.Slice(columns, func(i, j int) bool { return columns[i].Name < columns[j].Name })
		for _, column := range columns {
			_, _ = fmt.Fprintf(hash, "column:%s:%s:%d;", column.Name, column.Type, column.PK)
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// journalBeginner 由 *sql.DB 或独占的 *sql.Conn 实现。
type journalBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// buildJournalBaseline 在只读快照中导出全部业务表，生成可整批 Rewrite 的 payload。
// q 与 begin 必须来自同一连接/句柄，保证快照读取的一致性。
func buildJournalBaseline(ctx context.Context, q queryer, begin journalBeginner, owner, generation string) ([][]byte, error) {
	tables, err := loadJournalTables(ctx, q)
	if err != nil {
		return nil, err
	}
	builder := newBaselineBuilder(owner, generation, journalSchemaFingerprint(tables))
	tx, err := begin.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range tables {
		if err = snapshotJournalTable(ctx, tx, table, builder); err != nil {
			return nil, err
		}
	}
	sequences, err := loadJournalSequences(ctx, tx)
	if err != nil {
		return nil, err
	}
	return builder.finish(sequences)
}

// loadJournalSequences 与行快照在同一只读事务内读取，保证重建后游标不会倒退。
func loadJournalSequences(ctx context.Context, q queryer) ([]journalSequence, error) {
	rows, err := q.QueryContext(ctx, `SELECT name,seq FROM sqlite_sequence
		WHERE name NOT LIKE 'session_journal_%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var sequences []journalSequence
	for rows.Next() {
		var name string
		var seq sql.NullInt64
		if err = rows.Scan(&name, &seq); err != nil {
			return nil, err
		}
		if seq.Valid {
			sequences = append(sequences, journalSequence{Table: name, Seq: seq.Int64})
		}
	}
	return sequences, rows.Err()
}

func snapshotJournalTable(ctx context.Context, tx *sql.Tx, table journalTable, builder *baselineBuilder) error {
	// #nosec G202 -- 表名来自 sqlite_master 的已加载 schema，且经 quoteSQLIdent 转义。
	query := `SELECT * FROM ` + quoteSQLIdent(table.Name)
	if table.HasRowID {
		query = `SELECT rowid AS ` + quoteSQLIdent(journalRowIDColumn) + `,* FROM ` + quoteSQLIdent(table.Name)
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		dest := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range dest {
			pointers[i] = &dest[i]
		}
		if err = rows.Scan(pointers...); err != nil {
			return err
		}
		row, err := journalBaselineValues(table, columns, dest)
		if err != nil {
			return err
		}
		if err = builder.add(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

func journalBaselineValues(table journalTable, columns []string, values []any) (journalBaselineRow, error) {
	byName := make(map[string]any, len(columns))
	encoded := make(map[string]journalValue, len(columns))
	var rowID int64
	for i, name := range columns {
		if name == journalRowIDColumn {
			rowID, _ = values[i].(int64)
			continue
		}
		byName[name] = values[i]
		value, err := encodeJournalValue(values[i])
		if err != nil {
			return journalBaselineRow{}, fmt.Errorf("encode %s.%s: %w", table.Name, name, err)
		}
		encoded[name] = value
	}
	row, err := json.Marshal(encoded)
	if err != nil {
		return journalBaselineRow{}, err
	}
	keys := make([]journalPK, 0, len(table.PK)+1)
	if table.HasRowID {
		keys = append(keys, journalPK{Column: "rowid", Type: "integer", Value: json.RawMessage(strconv.FormatInt(rowID, 10))})
	}
	for _, column := range table.PK {
		value, ok := byName[column]
		if !ok {
			return journalBaselineRow{}, fmt.Errorf("%w: missing primary key %s.%s", ErrUnavailable, table.Name, column)
		}
		encodedKey, err := encodeJournalValue(value)
		if err != nil {
			return journalBaselineRow{}, err
		}
		keys = append(keys, journalPK{Column: column, Type: encodedKey.Type, Value: encodedKey.Value})
	}
	pk, err := json.Marshal(keys)
	if err != nil {
		return journalBaselineRow{}, err
	}
	return journalBaselineRow{Table: table.Name, PK: pk, Row: row}, nil
}

func encodeJournalValue(value any) (journalValue, error) {
	switch v := value.(type) {
	case nil:
		return journalValue{Type: "null"}, nil
	case int64:
		return journalValue{Type: "integer", Value: json.RawMessage(strconv.FormatInt(v, 10))}, nil
	case float64:
		return encodeJournalReal(v), nil
	case string:
		raw, err := json.Marshal(v)
		return journalValue{Type: "text", Value: raw}, err
	case []byte:
		raw, _ := json.Marshal(hex.EncodeToString(v))
		return journalValue{Type: "blob", Value: raw}, nil
	case bool:
		return encodeJournalBool(v), nil
	case time.Time:
		raw, err := json.Marshal(v.UTC().Format(time.RFC3339Nano))
		return journalValue{Type: "text", Value: raw}, err
	default:
		return journalValue{}, fmt.Errorf("%w: unsupported SQLite value %T", ErrUnavailable, value)
	}
}

// encodeJournalReal 用字符串承载 NaN/Inf，避免 JSON 数字编码失败。
func encodeJournalReal(value float64) journalValue {
	if !math.IsNaN(value) && !math.IsInf(value, 0) {
		return journalValue{Type: "real", Value: json.RawMessage(strconv.FormatFloat(value, 'g', -1, 64))}
	}
	raw, _ := json.Marshal(strconv.FormatFloat(value, 'g', -1, 64))
	return journalValue{Type: "real", Value: raw}
}

func encodeJournalBool(value bool) journalValue {
	if value {
		return journalValue{Type: "integer", Value: json.RawMessage("1")}
	}
	return journalValue{Type: "integer", Value: json.RawMessage("0")}
}
