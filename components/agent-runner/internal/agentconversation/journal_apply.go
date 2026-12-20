package agentconversation

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func (a *journalApplier) clearTables() error {
	names := make([]string, 0, len(a.tables))
	for name := range a.tables {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		// #nosec G202 -- name 来自 sqlite_master 的已加载 schema，且经 quoteSQLIdent 转义。
		if _, err := a.tx.ExecContext(a.ctx, `DELETE FROM `+quoteSQLIdent(name)); err != nil {
			return err
		}
	}
	return nil
}

func (a *journalApplier) applyUpsert(tableName string, rawPK, rawRow json.RawMessage) error {
	table, ok := a.tables[tableName]
	if !ok {
		return fmt.Errorf("%w: journal references unknown table %s", ErrUnavailable, tableName)
	}
	columns, args, err := journalUpsertValues(tableName, table, rawPK, rawRow)
	if err != nil {
		return err
	}
	statement := a.upsertSQL(table, columns)
	if _, err = a.tx.ExecContext(a.ctx, statement, args...); err != nil {
		return fmt.Errorf("%w: apply %s upsert: %w", ErrUnavailable, tableName, err)
	}
	return nil
}

func journalUpsertValues(tableName string, table journalTable, rawPK, rawRow json.RawMessage) ([]string, []any, error) {
	keys, err := decodeJournalKeys(tableName, rawPK)
	if err != nil {
		return nil, nil, err
	}
	row := map[string]journalValue{}
	if len(rawRow) > 0 {
		if err = json.Unmarshal(rawRow, &row); err != nil {
			return nil, nil, fmt.Errorf("%w: decode %s row: %w", ErrUnavailable, tableName, err)
		}
	}
	if table.HasRowID && len(keys) == 1 && keys[0].Column == "rowid" {
		row["rowid"] = journalValue{Type: keys[0].Type, Value: keys[0].Value}
	}
	if err = validateJournalRow(table, row); err != nil {
		return nil, nil, err
	}
	return journalRowArgs(tableName, row)
}

func journalRowArgs(tableName string, row map[string]journalValue) ([]string, []any, error) {
	columns := make([]string, 0, len(row))
	for name := range row {
		columns = append(columns, name)
	}
	sort.Strings(columns)
	args := make([]any, 0, len(columns))
	for _, name := range columns {
		value, err := decodeJournalValue(row[name])
		if err != nil {
			return nil, nil, fmt.Errorf("%w: decode %s.%s: %w", ErrUnavailable, tableName, name, err)
		}
		args = append(args, value)
	}
	return columns, args, nil
}

func (a *journalApplier) upsertSQL(table journalTable, columns []string) string {
	pk := table.PK
	if table.HasRowID {
		pk = []string{"rowid"}
	}
	signature := "upsert|" + table.Name + "|" + strings.Join(columns, ",") + "|" + strings.Join(pk, ",")
	if statement, ok := a.sql[signature]; ok {
		return statement
	}
	quoted := make([]string, len(columns))
	marks := make([]string, len(columns))
	inPK := map[string]bool{}
	for _, name := range pk {
		inPK[name] = true
	}
	for i, name := range columns {
		quoted[i] = quoteSQLIdent(name)
		marks[i] = "?"
	}
	var statement string
	if table.HasRowID {
		statement = `INSERT OR REPLACE INTO ` + quoteSQLIdent(table.Name) + `(` + strings.Join(quoted, ",") + `) VALUES(` + strings.Join(marks, ",") + `)`
	} else {
		var updates []string
		for _, name := range columns {
			if !inPK[name] {
				updates = append(updates, quoteSQLIdent(name)+`=excluded.`+quoteSQLIdent(name))
			}
		}
		conflict := make([]string, len(pk))
		for i, name := range pk {
			conflict[i] = quoteSQLIdent(name)
		}
		statement = `INSERT INTO ` + quoteSQLIdent(table.Name) + `(` + strings.Join(quoted, ",") + `) VALUES(` + strings.Join(marks, ",") + `) ON CONFLICT(` + strings.Join(conflict, ",") + `)`
		if len(updates) == 0 {
			statement += ` DO NOTHING`
		} else {
			statement += ` DO UPDATE SET ` + strings.Join(updates, ",")
		}
	}
	a.sql[signature] = statement
	return statement
}

func (a *journalApplier) applySequences(sequences []journalSequence) error {
	for _, sequence := range sequences {
		// AUTOINCREMENT 高水位只能升不能降，避免与已应用的更大游标冲突。
		result, err := a.tx.ExecContext(a.ctx,
			`UPDATE sqlite_sequence SET seq=CASE WHEN seq>? THEN seq ELSE ? END WHERE name=?`,
			sequence.Seq, sequence.Seq, sequence.Table)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err = a.tx.ExecContext(a.ctx, `INSERT INTO sqlite_sequence(name,seq) VALUES(?,?)`, sequence.Table, sequence.Seq); err != nil {
			return err
		}
	}
	return nil
}

func (a *journalApplier) applyDelete(tableName string, rawPK json.RawMessage) error {
	table, ok := a.tables[tableName]
	if !ok {
		return fmt.Errorf("%w: journal references unknown table %s", ErrUnavailable, tableName)
	}
	keys, err := decodeJournalKeys(tableName, rawPK)
	if err != nil {
		return err
	}
	if len(keys) != len(table.PK) && (!table.HasRowID || len(keys) != 1) {
		return fmt.Errorf("%w: %s primary key shape changed", ErrUnavailable, tableName)
	}
	conditions := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys))
	for _, key := range keys {
		value, err := decodeJournalValue(journalValue{Type: key.Type, Value: key.Value})
		if err != nil {
			return err
		}
		conditions = append(conditions, quoteSQLIdent(key.Column)+" IS ?")
		args = append(args, value)
	}
	// #nosec G202 -- tableName 来自 sqlite_master 的已加载 schema，且经 quoteSQLIdent 转义。
	statement := `DELETE FROM ` + quoteSQLIdent(tableName) + ` WHERE ` + strings.Join(conditions, " AND ")
	if _, err = a.tx.ExecContext(a.ctx, statement, args...); err != nil {
		return fmt.Errorf("%w: apply %s delete: %w", ErrUnavailable, tableName, err)
	}
	return nil
}

func decodeJournalKeys(tableName string, rawPK json.RawMessage) ([]journalPK, error) {
	var keys []journalPK
	if err := json.Unmarshal(rawPK, &keys); err != nil {
		return nil, fmt.Errorf("%w: decode %s primary key: %w", ErrUnavailable, tableName, err)
	}
	return keys, nil
}

func validateJournalRow(table journalTable, row map[string]journalValue) error {
	known := make(map[string]bool, len(table.Columns)+1)
	for _, column := range table.Columns {
		known[column.Name] = true
	}
	if table.HasRowID {
		known["rowid"] = true
	}
	for name := range row {
		if !known[name] {
			return fmt.Errorf("%w: journal references unknown column %s.%s", ErrUnavailable, table.Name, name)
		}
	}
	return nil
}

func decodeJournalValue(value journalValue) (any, error) {
	switch value.Type {
	case "null", "":
		return nil, nil
	case "integer":
		return strconv.ParseInt(string(value.Value), 10, 64)
	case "real":
		text := string(value.Value)
		if strings.HasPrefix(text, `"`) {
			if err := json.Unmarshal(value.Value, &text); err != nil {
				return nil, err
			}
		}
		return strconv.ParseFloat(text, 64)
	case "text":
		var text string
		err := json.Unmarshal(value.Value, &text)
		return text, err
	case "blob":
		var encoded string
		if err := json.Unmarshal(value.Value, &encoded); err != nil {
			return nil, err
		}
		return hex.DecodeString(encoded)
	default:
		return nil, fmt.Errorf("%w: unknown journal value type %q", ErrUnavailable, value.Type)
	}
}
