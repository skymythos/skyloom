package sessionjournal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitForRewriting(t *testing.T, j *Journal) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		j.mu.Lock()
		rewriting := j.rewriting
		j.mu.Unlock()
		if rewriting {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("Rewrite did not enter rewriting state")
		case <-ticker.C:
		}
	}
}

func assertNoRewriteTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".rewrite-") {
			t.Fatalf("leftover rewrite temp: %s", entry.Name())
		}
	}
}

func TestRewriteReplacesBaseline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "journal.log")
	j := openTest(t, path, Options{})
	mustAppendBatch(t, j, []byte(`{"old":1}`), []byte(`{"old":2}`))

	baseline := [][]byte{
		[]byte(`{"baseline":0}`),
		[]byte(`{"baseline":1}`),
		[]byte(`{"baseline":2}`),
	}
	positions, err := j.Rewrite(baseline)
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	assertBaselineState(t, j, positions, baseline)
	position, err := j.Append([]byte(`{"after":true}`))
	if err != nil {
		t.Fatalf("Append after Rewrite: %v", err)
	}
	if position.Sequence != uint64(len(baseline)) {
		t.Fatalf("append sequence = %d", position.Sequence)
	}
	assertNoRewriteTemps(t, dir)
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Fatalf("lock sidecar missing: %v", err)
	}

	closeJournal(t, j)
	assertReopenedBaseline(t, path, baseline, []byte(`{"after":true}`))
}

func assertBaselineState(t *testing.T, j *Journal, positions []RecordPosition, baseline [][]byte) {
	t.Helper()
	if len(positions) != len(baseline) {
		t.Fatalf("positions = %d", len(positions))
	}
	for i, position := range positions {
		if position.Sequence != uint64(i) {
			t.Fatalf("position %d sequence = %d", i, position.Sequence)
		}
	}
	if got := j.NextSequence(); got != uint64(len(baseline)) {
		t.Fatalf("NextSequence = %d", got)
	}
	records := mustReadAll(t, j)
	if len(records) != len(baseline) {
		t.Fatalf("records = %d", len(records))
	}
	for i, record := range records {
		if string(record.Payload) != string(baseline[i]) {
			t.Fatalf("record %d payload = %s", i, record.Payload)
		}
	}
}

func assertReopenedBaseline(t *testing.T, path string, baseline [][]byte, tail []byte) {
	t.Helper()
	reopened := openTest(t, path, Options{})
	if got := reopened.NextSequence(); got != uint64(len(baseline))+1 {
		t.Fatalf("reopened NextSequence = %d, want %d", got, len(baseline)+1)
	}
	replayed := mustReadAll(t, reopened)
	for i := range baseline {
		if string(replayed[i].Payload) != string(baseline[i]) {
			t.Fatalf("replayed baseline %d = %s", i, replayed[i].Payload)
		}
	}
	last := replayed[len(replayed)-1]
	if string(last.Payload) != string(tail) || last.Sequence != uint64(len(baseline)) {
		t.Fatalf("replayed tail = %+v", last)
	}
}

func TestRewriteEmptyBaseline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "journal.log")
	j := openTest(t, path, Options{})
	mustAppendBatch(t, j, []byte(`{"old":true}`))

	positions, err := j.Rewrite(nil)
	if err != nil {
		t.Fatalf("Rewrite empty: %v", err)
	}
	if len(positions) != 0 || j.NextSequence() != 0 {
		t.Fatalf("positions = %d, next = %d", len(positions), j.NextSequence())
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("file size = %d, want 0", info.Size())
	}
	position, err := j.Append([]byte(`{"fresh":true}`))
	if err != nil || position.Sequence != 0 {
		t.Fatalf("append after empty rewrite = %+v, %v", position, err)
	}
	assertNoRewriteTemps(t, dir)
}

func TestRewriteChunksLargeBaseline(t *testing.T) {
	j := openTest(t, testPath(t), Options{
		MaxRecordBytes:  8,
		MaxBatchBytes:   12,
		MaxBatchRecords: 2,
	})
	baseline := [][]byte{
		[]byte("aaaaa"), []byte("bbbbb"), []byte("ccccc"), []byte("ddddd"), []byte("eeeee"),
	}
	positions, err := j.Rewrite(baseline)
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	if len(positions) != len(baseline) {
		t.Fatalf("positions = %d", len(positions))
	}
	for i, position := range positions {
		if position.Sequence != uint64(i) {
			t.Fatalf("position %d sequence = %d", i, position.Sequence)
		}
	}
	if records := mustReadAll(t, j); len(records) != len(baseline) {
		t.Fatalf("records = %d", len(records))
	}
}

func TestRewriteDrainsInflightAndRejectsAppends(t *testing.T) {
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

	appendResult := make(chan error, 1)
	go func() {
		_, err := j.Append([]byte(`{"before":"rewrite"}`))
		appendResult <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("append fsync did not start")
	}

	type outcome struct {
		positions []RecordPosition
		err       error
	}
	rewriteResult := make(chan outcome, 1)
	go func() {
		positions, err := j.Rewrite([][]byte{[]byte(`{"baseline":true}`)})
		rewriteResult <- outcome{positions: positions, err: err}
	}()
	waitForRewriting(t, j)
	if _, err := j.Append([]byte(`{"during":"rewrite"}`)); !errors.Is(err, ErrRewriteInProgress) {
		t.Fatalf("append during rewrite = %v", err)
	}

	close(release)
	if err := <-appendResult; err != nil {
		t.Fatalf("inflight append: %v", err)
	}
	result := <-rewriteResult
	if result.err != nil || len(result.positions) != 1 || result.positions[0].Sequence != 0 {
		t.Fatalf("rewrite = %+v", result)
	}
	records := mustReadAll(t, j)
	if len(records) != 1 || string(records[0].Payload) != `{"baseline":true}` {
		t.Fatalf("records after rewrite = %+v", records)
	}
}

func TestRewriteLockSurvivesRename(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h := hooks{sync: func(f *os.File) error {
		info, err := f.Stat()
		if err == nil && info.IsDir() {
			once.Do(func() {
				close(started)
				<-release
			})
		}
		return f.Sync()
	}}
	path := testPath(t)
	seed := openTest(t, path, Options{})
	closeJournal(t, seed)
	j, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	defer func() { _ = j.Close() }()

	rewriteResult := make(chan error, 1)
	go func() {
		_, err := j.Rewrite([][]byte{[]byte(`{"baseline":true}`)})
		rewriteResult <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("directory fsync did not start")
	}
	if _, err := Open(path, Options{}); !errors.Is(err, ErrLocked) {
		t.Fatalf("Open during rewrite = %v", err)
	}
	close(release)
	if err := <-rewriteResult; err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
}

func TestRewriteAbortsAfterDrainFailure(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	writeErr := errors.New("append write boom")
	var failNext atomic.Bool
	h := hooks{write: func(f *os.File, buf []byte) (int, error) {
		if failNext.Load() && !strings.Contains(f.Name(), ".rewrite-") {
			once.Do(func() {
				close(started)
				<-release
			})
			return len(buf) / 2, writeErr
		}
		return f.Write(buf)
	}}
	dir := t.TempDir()
	path := filepath.Join(dir, "journal.log")
	j, err := openWithHooks(path, Options{GroupCommitWindow: time.Millisecond}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	mustAppendBatch(t, j, []byte(`{"durable":true}`))
	failNext.Store(true)

	appendResult := make(chan error, 1)
	go func() {
		_, err := j.Append([]byte(`{"failed":true}`))
		appendResult <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("failing append did not start")
	}
	rewriteResult := make(chan error, 1)
	go func() {
		_, err := j.Rewrite([][]byte{[]byte(`{"baseline":true}`)})
		rewriteResult <- err
	}()
	waitForRewriting(t, j)
	close(release)

	if err := <-appendResult; !errors.Is(err, ErrPoisoned) {
		t.Fatalf("failing append = %v", err)
	}
	if err := <-rewriteResult; !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Rewrite = %v", err)
	}
	if err := j.Close(); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Close = %v", err)
	}
	assertNoRewriteTemps(t, dir)
	assertOldPathAfterFailedRewrite(t, path)
}

func assertOldPathAfterFailedRewrite(t *testing.T, path string) {
	t.Helper()
	reopened := openTest(t, path, Options{})
	if got := reopened.NextSequence(); got != 1 {
		t.Fatalf("NextSequence = %d, want old durable record only", got)
	}
	records := mustReadAll(t, reopened)
	if len(records) != 1 || string(records[0].Payload) != `{"durable":true}` {
		t.Fatalf("old path was replaced: %+v", records)
	}
	position, err := reopened.Append([]byte(`{"after":"reopen"}`))
	if err != nil || position.Sequence != 1 {
		t.Fatalf("new writer append = %+v, %v", position, err)
	}
}

func TestRewriteSyncFailureKeepsOldLog(t *testing.T) {
	var fail atomic.Bool
	h := hooks{sync: func(f *os.File) error {
		if fail.Load() && strings.Contains(f.Name(), ".rewrite-") {
			return errors.New("rewrite sync boom")
		}
		return f.Sync()
	}}
	dir := t.TempDir()
	path := filepath.Join(dir, "journal.log")
	j, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	mustAppendBatch(t, j, []byte(`{"old":true}`))
	fail.Store(true)
	if _, err := j.Rewrite([][]byte{[]byte(`{"baseline":true}`)}); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Rewrite error = %v", err)
	}
	if err := j.Close(); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Close = %v", err)
	}
	assertNoRewriteTemps(t, dir)

	reopened := openTest(t, path, Options{})
	if got := reopened.NextSequence(); got != 1 {
		t.Fatalf("NextSequence = %d, want old log", got)
	}
	records := mustReadAll(t, reopened)
	if len(records) != 1 || string(records[0].Payload) != `{"old":true}` {
		t.Fatalf("old log lost: %+v", records)
	}
}

func TestRewriteDirectorySyncFailureInstallsBaseline(t *testing.T) {
	var failDir atomic.Bool
	h := hooks{sync: func(f *os.File) error {
		info, err := f.Stat()
		if failDir.Load() && err == nil && info.IsDir() {
			return errors.New("dir sync boom")
		}
		return f.Sync()
	}}
	path := testPath(t)
	j, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	mustAppendBatch(t, j, []byte(`{"old":true}`))
	failDir.Store(true)
	if _, err := j.Rewrite([][]byte{[]byte(`{"baseline":0}`), []byte(`{"baseline":1}`)}); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Rewrite error = %v", err)
	}
	if err := j.Close(); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Close = %v", err)
	}

	reopened := openTest(t, path, Options{})
	if got := reopened.NextSequence(); got != 2 {
		t.Fatalf("NextSequence = %d, want 2", got)
	}
	records := mustReadAll(t, reopened)
	if len(records) != 2 || string(records[0].Payload) != `{"baseline":0}` {
		t.Fatalf("baseline not installed: %+v", records)
	}
}

func TestRewriteRecordLimitDoesNotPoison(t *testing.T) {
	j := openTest(t, testPath(t), Options{MaxRecordBytes: 4, MaxBatchBytes: 4})
	if _, err := j.Rewrite([][]byte{[]byte("12345")}); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Rewrite oversized record = %v", err)
	}
	position, err := j.Append([]byte("1234"))
	if err != nil || position.Sequence != 0 {
		t.Fatalf("append after rejected rewrite = %+v, %v", position, err)
	}
}
