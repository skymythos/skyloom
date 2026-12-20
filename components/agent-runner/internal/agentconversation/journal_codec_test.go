package agentconversation

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func journalCodecApplier(t *testing.T, ddl ...string) (*Store, *sql.Tx, *journalApplier) {
	t.Helper()
	s := openJournalStore(t, canonicalTemp(t))
	for _, statement := range ddl {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	tables, err := loadJournalTables(t.Context(), tx)
	if err != nil {
		t.Fatal(err)
	}
	return s, tx, newJournalApplier(t.Context(), tx, tables)
}

func journalCodecUpsert(t *testing.T, applier *journalApplier, table, pk, row string) {
	t.Helper()
	if err := applier.applyUpsert(table, json.RawMessage(pk), json.RawMessage(row)); err != nil {
		t.Fatalf("upsert %s: %v", table, err)
	}
}

func TestJournalCodecApplyUpsertAndDelete(t *testing.T) {
	t.Parallel()
	s, tx, applier := journalCodecApplier(t)
	pk := `[{"c":"key","t":"text","v":"codec-key"}]`
	journalCodecUpsert(t, applier, "metadata", pk, `{"key":{"t":"text","v":"codec-key"},"value":{"t":"text","v":"1"}}`)
	journalCodecUpsert(t, applier, "metadata", pk, `{"key":{"t":"text","v":"codec-key"},"value":{"t":"text","v":"2"}}`)
	journalCodecUpsert(t, applier, "metadata", `[{"c":"key","t":"text","v":"delete-key"}]`,
		`{"key":{"t":"text","v":"delete-key"},"value":{"t":"text","v":"x"}}`)
	if err := applier.applyDelete("metadata", json.RawMessage(`[{"c":"key","t":"text","v":"delete-key"}]`)); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := s.db.QueryRow(`SELECT value FROM metadata WHERE key='codec-key'`).Scan(&value); err != nil || value != "2" {
		t.Fatalf("value=%q err=%v", value, err)
	}
	var deleted int
	if err := s.db.QueryRow(`SELECT count(*) FROM metadata WHERE key='delete-key'`).Scan(&deleted); err != nil || deleted != 0 {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
}

func TestJournalCodecApplyRowIDAndCompositeKeys(t *testing.T) {
	t.Parallel()
	s, tx, applier := journalCodecApplier(t,
		`CREATE TABLE journal_codec_freeform(value TEXT)`,
		`CREATE TABLE journal_codec_pair(a TEXT,b TEXT,value TEXT,PRIMARY KEY(a,b))`)
	journalCodecUpsert(t, applier, "journal_codec_freeform", `[{"c":"rowid","t":"integer","v":7}]`,
		`{"rowid":{"t":"integer","v":7},"value":{"t":"text","v":"free"}}`)
	journalCodecUpsert(t, applier, "journal_codec_pair", `[{"c":"a","t":"text","v":"a"},{"c":"b","t":"text","v":"b"}]`,
		`{"a":{"t":"text","v":"a"},"b":{"t":"text","v":"b"},"value":{"t":"text","v":"first"}}`)
	journalCodecUpsert(t, applier, "journal_codec_pair", `[{"c":"a","t":"text","v":"a"},{"c":"b","t":"text","v":"b"}]`,
		`{"a":{"t":"text","v":"a"},"b":{"t":"text","v":"b"},"value":{"t":"text","v":"second"}}`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := s.db.QueryRow(`SELECT value FROM journal_codec_freeform WHERE rowid=7`).Scan(&value); err != nil || value != "free" {
		t.Fatalf("rowid value=%q err=%v", value, err)
	}
	if err := s.db.QueryRow(`SELECT value FROM journal_codec_pair WHERE a='a' AND b='b'`).Scan(&value); err != nil || value != "second" {
		t.Fatalf("composite value=%q err=%v", value, err)
	}
}

func TestJournalCodecApplySequencesAndOnlyPK(t *testing.T) {
	t.Parallel()
	s, tx, applier := journalCodecApplier(t,
		`CREATE TABLE journal_codec_onlypk(id TEXT PRIMARY KEY)`,
		`CREATE TABLE journal_codec_auto(id INTEGER PRIMARY KEY AUTOINCREMENT,value TEXT)`)
	journalCodecUpsert(t, applier, "journal_codec_onlypk", `[{"c":"id","t":"text","v":"only"}]`, `{"id":{"t":"text","v":"only"}}`)
	if err := applier.applySequences([]journalSequence{{Table: "journal_codec_auto", Seq: 50}}); err != nil {
		t.Fatalf("insert sequence: %v", err)
	}
	if err := applier.applySequences([]journalSequence{{Table: "journal_codec_auto", Seq: 3}}); err != nil {
		t.Fatalf("update sequence: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var high int64
	if err := s.db.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name='journal_codec_auto'`).Scan(&high); err != nil || high != 50 {
		t.Fatalf("auto high water=%d err=%v", high, err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM journal_codec_onlypk WHERE id='only'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("onlypk count=%d err=%v", count, err)
	}
}

func TestJournalCodecApplyErrorPaths(t *testing.T) {
	t.Parallel()
	_, doneTx, _ := journalCodecApplier(t)
	if err := doneTx.Rollback(); err != nil {
		t.Fatal(err)
	}
	table := journalTable{Name: "codec", Columns: []journalColumn{{Name: "id"}, {Name: "value"}}, PK: []string{"id"}}
	applier := &journalApplier{ctx: t.Context(), tables: map[string]journalTable{"codec": table}, sql: map[string]string{}, tx: doneTx}
	if err := applier.applyUpsert("missing", json.RawMessage(`[]`), nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unknown upsert table error = %v", err)
	}
	if err := applier.applyDelete("missing", json.RawMessage(`[]`)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unknown delete table error = %v", err)
	}
	if err := applier.applyUpsert("codec", json.RawMessage(`{`), nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid pk error = %v", err)
	}
	if err := applier.applyUpsert("codec", json.RawMessage(`[{"c":"id","t":"text","v":"1"}]`), json.RawMessage(`{`)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid row error = %v", err)
	}
	if err := applier.applyUpsert("codec", json.RawMessage(`[{"c":"id","t":"text","v":"1"}]`),
		json.RawMessage(`{"unknown":{"t":"text","v":"x"}}`)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unknown column error = %v", err)
	}
	if err := applier.applyUpsert("codec", json.RawMessage(`[{"c":"id","t":"text","v":"1"}]`),
		json.RawMessage(`{"id":{"t":"bogus","v":1}}`)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("invalid value type error = %v", err)
	}
	if err := applier.applyDelete("codec", json.RawMessage(`[{"c":"id","t":"text","v":"1"}]`)); err == nil {
		t.Fatal("delete without transaction was accepted")
	}

	composite := journalTable{Name: "pair", Columns: []journalColumn{{Name: "a"}, {Name: "b"}}, PK: []string{"a", "b"}}
	shape := &journalApplier{ctx: t.Context(), tables: map[string]journalTable{"pair": composite}, sql: map[string]string{}}
	if err := shape.applyDelete("pair", json.RawMessage(`[{"c":"a","t":"text","v":"1"}]`)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("primary key shape error = %v", err)
	}
	if err := shape.applyDelete("pair", json.RawMessage(`[{"c":"a","t":"bogus","v":1},{"c":"b","t":"text","v":"2"}]`)); err == nil {
		t.Fatal("invalid key value was accepted")
	}
	if _, err := decodeJournalKeys("pair", json.RawMessage(`{`)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("decodeJournalKeys error = %v", err)
	}
	if err := validateJournalRow(composite, map[string]journalValue{"nope": {Type: "text"}}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("validateJournalRow error = %v", err)
	}
}

func TestJournalCodecUpsertSQLVariants(t *testing.T) {
	t.Parallel()
	applier := &journalApplier{sql: map[string]string{}}
	table := journalTable{Name: "t", Columns: []journalColumn{{Name: "id"}, {Name: "value"}}, PK: []string{"id"}}
	if sql := applier.upsertSQL(table, []string{"id", "value"}); !strings.Contains(sql, "DO UPDATE SET") {
		t.Fatalf("update upsert sql=%q", sql)
	}
	if cached := applier.upsertSQL(table, []string{"id", "value"}); cached == "" {
		t.Fatal("cached upsert sql is empty")
	}
	if sql := applier.upsertSQL(table, []string{"id"}); !strings.Contains(sql, "DO NOTHING") {
		t.Fatalf("do-nothing upsert sql=%q", sql)
	}
	rowid := journalTable{Name: "t", HasRowID: true, Columns: []journalColumn{{Name: "value"}}}
	if sql := applier.upsertSQL(rowid, []string{"rowid", "value"}); !strings.Contains(sql, "INSERT OR REPLACE") {
		t.Fatalf("rowid upsert sql=%q", sql)
	}

	columns, args, err := journalUpsertValues("t", rowid, json.RawMessage(`[{"c":"rowid","t":"integer","v":5}]`),
		json.RawMessage(`{"value":{"t":"text","v":"x"}}`))
	if err != nil || len(columns) != 2 || len(args) != 2 || args[0] != int64(5) || args[1] != "x" {
		t.Fatalf("rowid values columns=%v args=%v err=%v", columns, args, err)
	}
}

func TestJournalCodecSequencesAndClearErrorPaths(t *testing.T) {
	t.Parallel()
	_, tx, _ := journalCodecApplier(t)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	closed := newJournalApplier(t.Context(), tx, nil)
	closed.tables = map[string]journalTable{"journal_codec_missing": {Name: "journal_codec_missing"}}
	if err := closed.clearTables(); err == nil {
		t.Fatal("clearTables ignored missing table")
	}
	if err := closed.applySequences([]journalSequence{{Table: "journal_codec_missing", Seq: 1}}); err == nil {
		t.Fatal("applySequences ignored closed transaction")
	}
	deleteApplier := &journalApplier{ctx: t.Context(), tx: tx, sql: map[string]string{},
		tables: map[string]journalTable{"journal_codec_missing": {Name: "journal_codec_missing", PK: []string{"id"}}}}
	if err := deleteApplier.applyDelete("journal_codec_missing", json.RawMessage(`[{"c":"id","t":"text","v":"1"}]`)); err == nil {
		t.Fatal("applyDelete ignored closed transaction")
	}
}

func TestJournalCodecDecodeValueBranches(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		value journalValue
		want  any
	}{
		{"null", journalValue{Type: "null"}, nil},
		{"empty-type", journalValue{Type: ""}, nil},
		{"integer", journalValue{Type: "integer", Value: json.RawMessage(`42`)}, int64(42)},
		{"real", journalValue{Type: "real", Value: json.RawMessage(`3.5`)}, 3.5},
		{"real-quoted", journalValue{Type: "real", Value: json.RawMessage(`"NaN"`)}, math.NaN()},
		{"text", journalValue{Type: "text", Value: json.RawMessage(`"hi"`)}, "hi"},
		{"blob", journalValue{Type: "blob", Value: json.RawMessage(`"00ff"`)}, []byte{0x00, 0xff}},
	}
	for _, tc := range cases {
		got, err := decodeJournalValue(tc.value)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if tc.name == "real-quoted" {
			if f, ok := got.(float64); !ok || !math.IsNaN(f) {
				t.Fatalf("%s got %#v", tc.name, got)
			}
			continue
		}
		if !jsonEqual(got, tc.want) {
			t.Fatalf("%s got %#v want %#v", tc.name, got, tc.want)
		}
	}
	for _, bad := range []journalValue{
		{Type: "integer", Value: json.RawMessage(`x`)},
		{Type: "real", Value: json.RawMessage(`"x\"y`)},
		{Type: "text", Value: json.RawMessage(`hi`)},
		{Type: "blob", Value: json.RawMessage(`x`)},
		{Type: "blob", Value: json.RawMessage(`"zz"`)},
		{Type: "bogus", Value: json.RawMessage(`1`)},
	} {
		if _, err := decodeJournalValue(bad); err == nil {
			t.Fatalf("decode accepted %#v", bad)
		}
	}
}

func jsonEqual(got, want any) bool {
	gotRaw, _ := json.Marshal(got)
	wantRaw, _ := json.Marshal(want)
	return bytes.Equal(gotRaw, wantRaw)
}

func TestJournalCodecEncodeRoundTrip(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 2, 3, 4, 5, 6, 7, time.UTC)
	values := []any{nil, int64(-9), 1.25, math.NaN(), math.Inf(1), "text", []byte{0x00, 0xfe}, true, false, at}
	for _, value := range values {
		encoded, err := encodeJournalValue(value)
		if err != nil {
			t.Fatalf("encode %#v: %v", value, err)
		}
		decoded, err := decodeJournalValue(encoded)
		if err != nil {
			t.Fatalf("decode %#v: %v", encoded, err)
		}
		switch original := value.(type) {
		case float64:
			f, ok := decoded.(float64)
			if !ok || (math.IsNaN(original) && !math.IsNaN(f)) {
				t.Fatalf("float round trip %#v => %#v", original, decoded)
			}
		case bool:
			want := int64(0)
			if original {
				want = 1
			}
			if decoded != want {
				t.Fatalf("bool round trip %#v => %#v", original, decoded)
			}
		case time.Time:
			if decoded != original.Format(time.RFC3339Nano) {
				t.Fatalf("time round trip %#v => %#v", original, decoded)
			}
		default:
			if !jsonEqual(decoded, original) {
				t.Fatalf("round trip %#v => %#v", original, decoded)
			}
		}
	}
	if _, err := encodeJournalValue(struct{}{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unsupported value error = %v", err)
	}
	if encoded := encodeJournalReal(math.NaN()); encoded.Type != "real" || encoded.Value[0] != '"' {
		t.Fatalf("NaN encoding=%#v", encoded)
	}
	if encoded := encodeJournalBool(true); string(encoded.Value) != "1" {
		t.Fatalf("bool encoding=%#v", encoded)
	}
}

func TestJournalCodecSchemaFingerprint(t *testing.T) {
	t.Parallel()
	one := []journalTable{{Name: "a", Columns: []journalColumn{{Name: "z", Type: "TEXT"}, {Name: "a", Type: "INT"}}, PK: []string{"a"}}}
	two := []journalTable{{Name: "a", HasRowID: true, Columns: []journalColumn{{Name: "a", Type: "INT"}}}}
	if journalSchemaFingerprint(one) == journalSchemaFingerprint(two) {
		t.Fatal("different schemas produced the same fingerprint")
	}
	if journalSchemaFingerprint(one) != journalSchemaFingerprint([]journalTable{{Name: "a", Columns: []journalColumn{{Name: "a", Type: "INT"}, {Name: "z", Type: "TEXT"}}, PK: []string{"a"}}}) {
		t.Fatal("column order changed the fingerprint")
	}
}

func TestJournalCodecBaselineBuilderBoundaries(t *testing.T) {
	t.Parallel()
	badRow := journalBaselineRow{Table: "t", PK: json.RawMessage(`[]`), Row: json.RawMessage(`{`)}
	builder := newBaselineBuilder("owner", "gen", "schema")
	if err := builder.add(badRow); err == nil {
		t.Fatal("add accepted invalid raw row")
	}
	for i := range journalMaxBaselineRows + 1 {
		row := journalBaselineRow{Table: "t", PK: json.RawMessage(`[{"c":"k","t":"integer","v":` + itoa(i) + `}]`),
			Row: json.RawMessage(`{"k":{"t":"integer","v":` + itoa(i) + `}}`)}
		if err := builder.add(row); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	payloads, err := builder.finish([]journalSequence{{Table: "t", Seq: 9}})
	if err != nil {
		t.Fatal(err)
	}
	if len(payloads) < 2 {
		t.Fatalf("expected split baseline parts, got %d", len(payloads))
	}
	for part, raw := range payloads {
		var payload journalPayload
		if err = json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Part != part || payload.Reset != (part == 0) || payload.Last != (part == len(payloads)-1) {
			t.Fatalf("part %d metadata=%+v", part, payload)
		}
		if payload.Last && len(payload.Sequences) != 1 {
			t.Fatalf("last part sequences=%v", payload.Sequences)
		}
	}

	oversize := newBaselineBuilder("owner", "gen", "schema")
	oversize.rows = []journalBaselineRow{{Table: "t", PK: json.RawMessage(`[]`),
		Row: json.RawMessage(`"` + strings.Repeat("x", journalMaxPayloadBytes) + `"`)}}
	if err := oversize.flushPart(true); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("oversize part error = %v", err)
	}
	broken := newBaselineBuilder("owner", "gen", "schema")
	broken.rows = []journalBaselineRow{{Table: "t", PK: json.RawMessage(`[]`), Row: json.RawMessage(`{`)}}
	if err := broken.flushPart(true); err == nil {
		t.Fatal("flushPart accepted invalid raw row")
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 4)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func TestJournalCodecBaselineSnapshotRowID(t *testing.T) {
	t.Parallel()
	s := openJournalStore(t, canonicalTemp(t))
	if _, err := s.db.Exec(`CREATE TABLE journal_codec_freeform(value TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO journal_codec_freeform(value) VALUES('probe')`); err != nil {
		t.Fatal(err)
	}
	payloads, err := buildJournalBaseline(t.Context(), s.db, s.db, "owner", "generation")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, raw := range payloads {
		var payload journalPayload
		if err = json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		for _, row := range payload.Rows {
			if row.Table != "journal_codec_freeform" {
				continue
			}
			found = true
			var keys []journalPK
			if err = json.Unmarshal(row.PK, &keys); err != nil {
				t.Fatal(err)
			}
			if len(keys) != 1 || keys[0].Column != "rowid" || string(keys[0].Value) == "" {
				t.Fatalf("freeform keys=%+v", keys)
			}
			if !strings.Contains(string(row.Row), `"value"`) {
				t.Fatalf("freeform row=%s", row.Row)
			}
		}
	}
	if !found {
		t.Fatal("baseline did not include rowid-only table")
	}
}

func TestJournalCodecBaselineValueErrors(t *testing.T) {
	t.Parallel()
	rowid := journalTable{Name: "free", HasRowID: true, Columns: []journalColumn{{Name: "value"}}}
	row, err := journalBaselineValues(rowid, []string{journalRowIDColumn, "value"}, []any{int64(11), "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(row.PK), "rowid") || !strings.Contains(string(row.Row), `"value"`) {
		t.Fatalf("rowid row=%+v", row)
	}
	pk := journalTable{Name: "t", Columns: []journalColumn{{Name: "value"}}, PK: []string{"id"}}
	if _, err = journalBaselineValues(pk, []string{"value"}, []any{"x"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing primary key error = %v", err)
	}
	if _, err = journalBaselineValues(pk, []string{"id", "value"}, []any{"id", struct{}{}}); err == nil {
		t.Fatal("unsupported baseline value was accepted")
	}
}

func TestJournalCodecSnapshotAndSequenceErrors(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "closed.sqlite")
	closed, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err = closed.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = buildJournalBaseline(t.Context(), closed, closed, "owner", "generation"); err == nil {
		t.Fatal("buildJournalBaseline accepted closed database")
	}
	if _, err = loadJournalSequences(t.Context(), closed); err == nil {
		t.Fatal("loadJournalSequences accepted closed database")
	}
	_, tx, _ := journalCodecApplier(t)
	if err = snapshotJournalTable(t.Context(), tx, journalTable{Name: "journal_codec_absent"}, newBaselineBuilder("owner", "gen", "")); err == nil {
		t.Fatal("snapshotJournalTable accepted missing table")
	}
}
