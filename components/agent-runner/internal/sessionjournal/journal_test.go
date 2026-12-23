package sessionjournal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "journal.log")
}

func openTest(t *testing.T, path string, opts Options) *Journal {
	t.Helper()
	j, err := Open(path, opts)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j
}

func payloadJSON(n int) []byte {
	return []byte(fmt.Sprintf(`{"n":%d}`, n))
}

func mustAppendBatch(t *testing.T, j *Journal, payloads ...[]byte) []RecordPosition {
	t.Helper()
	positions, err := j.AppendBatch(payloads)
	if err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	return positions
}

func mustReadAll(t *testing.T, j *Journal) []Record {
	t.Helper()
	records, err := j.Read(0, 0)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return records
}

func TestAppendAndReplay(t *testing.T) {
	j := openTest(t, testPath(t), Options{})
	first := []byte(`{"message":"first"}`)
	second := []byte(`{"message":"second"}`)

	pos0, err := j.Append(first)
	if err != nil {
		t.Fatalf("Append first: %v", err)
	}
	pos1, err := j.Append(second)
	if err != nil {
		t.Fatalf("Append second: %v", err)
	}
	if pos0.Sequence != 0 || pos0.Offset != 0 {
		t.Fatalf("first position = %+v", pos0)
	}
	wantOffset := int64(headerSize) + int64(len(first))
	if pos1.Sequence != 1 || pos1.Offset != wantOffset {
		t.Fatalf("second position = %+v, want offset %d", pos1, wantOffset)
	}
	if got := j.NextSequence(); got != 2 {
		t.Fatalf("NextSequence = %d, want 2", got)
	}

	var records []Record
	if err := j.Replay(0, func(r Record) error {
		records = append(records, r)
		return nil
	}); err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("replayed %d records", len(records))
	}
	if string(records[0].Payload) != string(first) || string(records[1].Payload) != string(second) {
		t.Fatalf("payloads = %q, %q", records[0].Payload, records[1].Payload)
	}
	if records[1].Offset != pos1.Offset || records[1].Sequence != 1 {
		t.Fatalf("replayed position = %+v", records[1])
	}
}

func TestAppendBatchAndReadFromSequence(t *testing.T) {
	j := openTest(t, testPath(t), Options{})
	payloads := [][]byte{payloadJSON(0), payloadJSON(1), payloadJSON(2)}
	positions := mustAppendBatch(t, j, payloads...)
	if len(positions) != len(payloads) {
		t.Fatalf("got %d positions", len(positions))
	}
	for i, position := range positions {
		if position.Sequence != uint64(i) {
			t.Fatalf("position %d sequence = %d", i, position.Sequence)
		}
		if i == 0 {
			continue
		}
		want := positions[i-1].Offset + int64(headerSize) + int64(len(payloads[i-1]))
		if position.Offset != want {
			t.Fatalf("position %d offset = %d, want %d", i, position.Offset, want)
		}
	}

	records, err := j.Read(1, 2)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(records) != 2 || records[0].Sequence != 1 || records[1].Sequence != 2 {
		t.Fatalf("records = %+v", records)
	}
	if got := mustReadAll(t, j); len(got) != 3 {
		t.Fatalf("read all got %d", len(got))
	}
	if records, err := j.Read(3, 0); err != nil || len(records) != 0 {
		t.Fatalf("Read at next sequence = %v, %v", records, err)
	}
	if _, err := j.Read(4, 0); !errors.Is(err, ErrSequenceGap) {
		t.Fatalf("Read beyond next error = %v", err)
	}
}

func TestConcurrentAppends(t *testing.T) {
	j := openTest(t, testPath(t), Options{})
	const count = 64
	positions := make([]RecordPosition, count)
	errs := make([]error, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			<-start
			positions[i], errs[i] = j.Append(payloadJSON(i))
		})
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	assertUniqueSequences(t, positions, count)
	records := mustReadAll(t, j)
	if len(records) != count {
		t.Fatalf("read %d records, want %d", len(records), count)
	}
	seen := make(map[string]bool, count)
	for _, record := range records {
		seen[string(record.Payload)] = true
	}
	for i := range count {
		if !seen[string(payloadJSON(i))] {
			t.Fatalf("missing payload %d", i)
		}
	}
}

func assertUniqueSequences(t *testing.T, positions []RecordPosition, count int) {
	t.Helper()
	seen := make(map[uint64]bool, count)
	for _, position := range positions {
		if position.Sequence >= uint64(count) {
			t.Fatalf("sequence %d out of range", position.Sequence)
		}
		if seen[position.Sequence] {
			t.Fatalf("duplicate sequence %d", position.Sequence)
		}
		seen[position.Sequence] = true
	}
	for seq := uint64(0); seq < uint64(count); seq++ {
		if !seen[seq] {
			t.Fatalf("missing sequence %d", seq)
		}
	}
}

func TestGroupCommitCoalescesSyncs(t *testing.T) {
	var syncs atomic.Int64
	h := hooks{sync: func(f *os.File) error {
		if info, err := f.Stat(); err == nil && info.IsDir() {
			return f.Sync()
		}
		syncs.Add(1)
		return f.Sync()
	}}
	path := testPath(t)
	j, err := openWithHooks(path, Options{
		GroupCommitWindow: time.Second,
		MaxGroupBytes:     1 << 20,
	}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	defer func() { _ = j.Close() }()

	const count = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, count)
	for i := range count {
		wg.Go(func() {
			<-start
			_, errs[i] = j.Append(payloadJSON(i))
		})
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if got := syncs.Load(); got < 1 || got >= count {
		t.Fatalf("fsync count = %d for %d appends; group commit did not coalesce", got, count)
	}
}

func TestAppendReturnsOnlyAfterSync(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h := hooks{sync: func(f *os.File) error {
		if info, err := f.Stat(); err == nil && info.IsDir() {
			return f.Sync()
		}
		once.Do(func() {
			close(started)
			<-release
		})
		return f.Sync()
	}}
	j, err := openWithHooks(testPath(t), Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	defer func() { _ = j.Close() }()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	result := make(chan error, 1)
	go func() {
		_, err := j.Append(payloadJSON(1))
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("sync was not called")
	}
	select {
	case err := <-result:
		t.Fatalf("Append returned before fsync: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("Append: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Append did not return after fsync")
	}
}

func TestCloseDrainsPendingAppends(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h := hooks{sync: func(f *os.File) error {
		if info, err := f.Stat(); err == nil && info.IsDir() {
			return f.Sync()
		}
		once.Do(func() {
			close(started)
			<-release
		})
		return f.Sync()
	}}
	path := testPath(t)
	j, err := openWithHooks(path, Options{GroupCommitWindow: time.Millisecond}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	defer func() { _ = j.Close() }()

	const extra = 10
	errs := make([]error, extra+1)
	var wg sync.WaitGroup
	wg.Go(func() {
		_, errs[0] = j.Append(payloadJSON(0))
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first fsync did not start")
	}
	for i := range extra {
		wg.Go(func() {
			_, errs[i+1] = j.Append(payloadJSON(i + 1))
		})
	}
	waitForPending(t, j, extra)

	closeDone := make(chan error, 1)
	go func() { closeDone <- j.Close() }()
	close(release)
	wg.Wait()
	if err := <-closeDone; err != nil {
		t.Fatalf("Close: %v", err)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("append %d during close: %v", i, err)
		}
	}
	reopened := openTest(t, path, Options{})
	verifySequentialRecords(t, reopened, extra+1)
}

func verifySequentialRecords(t *testing.T, j *Journal, want int) {
	t.Helper()
	records := mustReadAll(t, j)
	if len(records) != want {
		t.Fatalf("log has %d records, want %d", len(records), want)
	}
	for i, record := range records {
		if record.Sequence != uint64(i) {
			t.Fatalf("record %d sequence = %d", i, record.Sequence)
		}
	}
}

func waitForPending(t *testing.T, j *Journal, want int) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		j.mu.Lock()
		pending := len(j.pending)
		j.mu.Unlock()
		if pending == want {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("pending appends did not reach %d", want)
		case <-ticker.C:
		}
	}
}

func TestAppendAfterClose(t *testing.T) {
	j := openTest(t, testPath(t), Options{})
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := j.Append(payloadJSON(1)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Append after Close error = %v", err)
	}
	if _, err := j.AppendBatch([][]byte{payloadJSON(1)}); !errors.Is(err, ErrClosed) {
		t.Fatalf("AppendBatch after Close error = %v", err)
	}
}

func TestLimits(t *testing.T) {
	j := openTest(t, testPath(t), Options{
		MaxRecordBytes:  8,
		MaxBatchRecords: 2,
		MaxBatchBytes:   12,
		MaxGroupBytes:   12,
	})
	if _, err := j.Append([]byte("123456789")); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("oversized record error = %v", err)
	}
	if _, err := j.AppendBatch([][]byte{[]byte("a"), []byte("b"), []byte("c")}); !errors.Is(err, ErrBatchTooLarge) {
		t.Fatalf("oversized record count error = %v", err)
	}
	if _, err := j.AppendBatch([][]byte{[]byte("1234567"), []byte("7654321")}); !errors.Is(err, ErrBatchTooLarge) {
		t.Fatalf("oversized batch bytes error = %v", err)
	}
	if _, err := j.AppendBatch(nil); !errors.Is(err, ErrEmptyBatch) {
		t.Fatalf("empty batch error = %v", err)
	}
	if _, err := j.Append([]byte("12345678")); err != nil {
		t.Fatalf("valid append: %v", err)
	}
}

func TestAppendJSON(t *testing.T) {
	j := openTest(t, testPath(t), Options{})
	positions, err := j.AppendJSON([]json.RawMessage{
		json.RawMessage(`{"a":1}`),
		json.RawMessage(`{"a":2}`),
	})
	if err != nil {
		t.Fatalf("AppendJSON: %v", err)
	}
	if len(positions) != 2 || positions[1].Sequence != 1 {
		t.Fatalf("positions = %+v", positions)
	}
}

func TestDisableGroupWaitAndUnsafeNoSync(t *testing.T) {
	path := testPath(t)
	var syncCalls int
	j, err := openWithHooks(path, Options{
		DisableGroupWait:  true,
		GroupCommitWindow: 2 * time.Second,
	}, hooks{
		sync: func(*os.File) error {
			syncCalls++
			return nil
		},
	})
	if err != nil {
		t.Fatalf("openWithHooks DisableGroupWait: %v", err)
	}
	started := time.Now()
	if _, err := j.Append(payloadJSON(1)); err != nil {
		t.Fatalf("Append DisableGroupWait: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("DisableGroupWait waited %v for GroupCommitWindow", elapsed)
	}
	if syncCalls == 0 {
		t.Fatal("expected sync hook to run when UnsafeNoSync is false")
	}
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	fastPath := testPath(t)
	fj, err := Open(fastPath, Options{DisableGroupWait: true, UnsafeNoSync: true})
	if err != nil {
		t.Fatalf("Open UnsafeNoSync: %v", err)
	}
	if _, err := fj.Append(payloadJSON(2)); err != nil {
		t.Fatalf("Append UnsafeNoSync: %v", err)
	}
	if _, err := fj.Rewrite([][]byte{payloadJSON(3)}); err != nil {
		t.Fatalf("Rewrite UnsafeNoSync: %v", err)
	}
	if err := fj.Close(); err != nil {
		t.Fatalf("Close UnsafeNoSync: %v", err)
	}
	reopened := openTest(t, fastPath, Options{})
	records := mustReadAll(t, reopened)
	if len(records) != 1 || string(records[0].Payload) != string(payloadJSON(3)) {
		t.Fatalf("replayed records = %+v", records)
	}
}
