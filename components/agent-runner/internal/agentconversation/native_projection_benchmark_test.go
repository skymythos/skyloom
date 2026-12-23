package agentconversation

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// BenchmarkNativeProjectionRestore 比较同一SQLite数据上的旧历史恢复与持久检查点恢复。
// 不包括消息快照写入、journal或网络，不据此推算端到端流式吞吐。
func BenchmarkNativeProjectionRestore(b *testing.B) {
	for _, count := range []int{1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			s := benchmarkNativeProjectionStore(b, count)
			for _, checkpoint := range []bool{false, true} {
				name := "history-replay"
				if checkpoint {
					name = "checkpoint"
				}
				b.Run(name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						tx, err := s.db.BeginTx(b.Context(), &sql.TxOptions{ReadOnly: true})
						if err != nil {
							b.Fatal(err)
						}
						var p nativeSegmentProjection
						if checkpoint {
							p, err = nativeProjection(b.Context(), tx, "bench-projection", "bench-projection-turn", uint64(count))
						} else {
							p, err = replayNativeProjection(b.Context(), tx, "bench-projection", "bench-projection-turn", uint64(count+1))
						}
						rollbackErr := tx.Rollback()
						if err != nil || rollbackErr != nil {
							b.Fatalf("read=%v rollback=%v", err, rollbackErr)
						}
						if len(p.snapshot().text) != count {
							b.Fatal("projection changed content")
						}
					}
				})
			}
		})
	}
}

func benchmarkNativeProjectionStore(b *testing.B, count int) *Store {
	b.Helper()
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	s, err := Open(root, "owner")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	q := fixture("bench-projection")
	if _, _, err = s.Accept(b.Context(), q, "bench"); err != nil {
		b.Fatal(err)
	}
	if err = s.Start(b.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		b.Fatal(err)
	}
	for first := 1; first <= count; first += 256 {
		last := min(first+255, count)
		frames := make([]native.Event, 0, last-first+1)
		for i := first; i <= last; i++ {
			frames = append(frames, native.Event{Sequence: uint64(i), Kind: "message", Text: "x"})
		}
		if err = s.AppendNativeBatch(b.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, frames); err != nil {
			b.Fatal(err)
		}
	}
	return s
}
