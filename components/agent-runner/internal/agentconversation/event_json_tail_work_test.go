package agentconversation

import (
	"database/sql/driver"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"modernc.org/sqlite"
)

var nativeTailReadProbe struct {
	once sync.Once
	rows atomic.Int64
	err  error
}

// 非确定性标量探针按真实候选行计数；不改变生产ORDER BY的表达式。
// 负对照故意改变排序表达式，证明同一探针能识别全Turn排序。
func TestEventJSONIndexesNativeTailVisitsOneEntryAsHistoryGrows(t *testing.T) {
	nativeTailReadProbe.once.Do(func() {
		nativeTailReadProbe.err = sqlite.RegisterScalarFunction("fusion_native_tail_probe", 1, func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
			nativeTailReadProbe.rows.Add(1)
			return int64(1), nil
		})
	})
	if nativeTailReadProbe.err != nil {
		t.Fatal(nativeTailReadProbe.err)
	}
	s := openTest(t)
	q := startContentTurn(t, s, "bounded-native-tail")
	previous := 0
	for _, total := range []int{1000, 10000} {
		seedNativeTailIndex(t, s, q.Conversation.ID, q.Turn.ID, previous+1, total)
		probe := strings.Replace(lastNativeSequenceSQL, " ORDER BY ", " AND fusion_native_tail_probe(json_extract(document,'$.data.sequence')) ORDER BY ", 1)
		assertNativeTailVisits(t, s, q.Turn.ID, probe, total, 1)
		negative := strings.Replace(probe, "ORDER BY json_extract(document,'$.data.sequence') DESC", "ORDER BY -json_extract(document,'$.data.sequence') ASC", 1)
		assertNativeTailVisits(t, s, q.Turn.ID, negative, total, int64(total))
		t.Logf("native历史%d条：生产排序候选1条；失配排序负对照候选%d条", total, total)
		previous = total
	}
}

func seedNativeTailIndex(t *testing.T, s *Store, conv, turn string, first, last int) {
	t.Helper()
	_, err := s.db.ExecContext(t.Context(), `WITH RECURSIVE numbers(n) AS (SELECT ? UNION ALL SELECT n+1 FROM numbers WHERE n<?)
 INSERT INTO events(conversation,turn,sequence,document) SELECT ?,?,n+100,
 json_object('type','agent.acp','data',json_object('sequence',n,'kind','message','text','x')) FROM numbers`, first, last, conv, turn)
	if err != nil {
		t.Fatal(err)
	}
}

func assertNativeTailVisits(t *testing.T, s *Store, turn, query string, want int, visits int64) {
	t.Helper()
	nativeTailReadProbe.rows.Store(0)
	var last int
	if err := s.db.QueryRowContext(t.Context(), query, turn).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if last != want || nativeTailReadProbe.rows.Load() != visits {
		t.Fatalf("native tail=%d visits=%d want=%d/%d", last, nativeTailReadProbe.rows.Load(), want, visits)
	}
}
