package sessionjournal

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
)

func TestOpenSyncsDirectoryOnCreate(t *testing.T) {
	var dirSyncs atomic.Int64
	h := hooks{sync: func(f *os.File) error {
		info, err := f.Stat()
		if err == nil && info.IsDir() {
			dirSyncs.Add(1)
		}
		return f.Sync()
	}}
	path := testPath(t)
	j, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	if got := dirSyncs.Load(); got != 1 {
		t.Fatalf("directory sync count = %d, want 1", got)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := dirSyncs.Load(); got != 1 {
		t.Fatalf("existing file synced directory again: %d", got)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopened: %v", err)
	}
}

func TestOpenDirectorySyncFailureRemovesNewFile(t *testing.T) {
	dirErr := errors.New("directory sync boom")
	h := hooks{sync: func(f *os.File) error {
		info, err := f.Stat()
		if err == nil && info.IsDir() {
			return dirErr
		}
		return f.Sync()
	}}
	path := testPath(t)
	if _, err := openWithHooks(path, Options{}, h); !errors.Is(err, dirErr) {
		t.Fatalf("Open error = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new data file was not removed: %v", err)
	}
	reopened := openTest(t, path, Options{})
	if _, err := reopened.Append([]byte(`{"after":"retry"}`)); err != nil {
		t.Fatalf("append after retry: %v", err)
	}
}

func TestSyncFailurePoisonsJournal(t *testing.T) {
	syncErr := errors.New("sync boom")
	h := hooks{sync: func(*os.File) error { return syncErr }}
	path := testPath(t)
	seed := openTest(t, path, Options{})
	closeJournal(t, seed)
	j, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	if _, err := j.Append([]byte(`{"n":1}`)); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Append after sync failure = %v", err)
	}
	if got := j.NextSequence(); got != 0 {
		t.Fatalf("NextSequence after failed sync = %d, want 0", got)
	}
	if _, err := j.Append([]byte(`{"n":2}`)); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("second Append = %v, want poisoned", err)
	}
	if err := j.Close(); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Close = %v, want poisoned", err)
	}
	// fsync failed, so durability is unknown. Simulate the written bytes
	// having been lost with the failed sync before reopening.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatalf("truncate after failed sync: %v", err)
	}

	reopened := openTest(t, path, Options{})
	if got := reopened.NextSequence(); got != 0 {
		t.Fatalf("reopened NextSequence = %d, want 0", got)
	}
	if _, err := reopened.Append([]byte(`{"after":"reopen"}`)); err != nil {
		t.Fatalf("append after reopen: %v", err)
	}
}

func TestWriteFailurePoisonsAndRecoveryTruncates(t *testing.T) {
	writeErr := errors.New("write boom")
	h := hooks{write: func(_ *os.File, buf []byte) (int, error) {
		return len(buf) / 2, writeErr
	}}
	path := testPath(t)
	j, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	if _, err := j.Append([]byte(`{"n":1}`)); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Append after write failure = %v", err)
	}
	if _, err := j.Append([]byte(`{"n":2}`)); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("second Append = %v", err)
	}
	if err := j.Close(); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Close = %v", err)
	}

	reopened := openTest(t, path, Options{})
	if got := reopened.NextSequence(); got != 0 {
		t.Fatalf("reopened NextSequence = %d, want 0", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("torn tail size = %d, want 0", info.Size())
	}
}

func TestWriteFailureKeepsAcknowledgedPrefix(t *testing.T) {
	var fail atomic.Bool
	h := hooks{sync: func(f *os.File) error {
		if fail.Load() {
			return errors.New("sync boom")
		}
		return f.Sync()
	}}
	path := testPath(t)
	j, err := openWithHooks(path, Options{}, h)
	if err != nil {
		t.Fatalf("openWithHooks: %v", err)
	}
	if _, err := j.Append([]byte(`{"acked":true}`)); err != nil {
		t.Fatalf("first Append: %v", err)
	}
	fail.Store(true)
	if _, err := j.Append([]byte(`{"acked":false}`)); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("failed Append = %v", err)
	}
	if err := j.Close(); !errors.Is(err, ErrPoisoned) {
		t.Fatalf("Close = %v", err)
	}

	reopened := openTest(t, path, Options{})
	records := mustReadAll(t, reopened)
	if len(records) == 0 || string(records[0].Payload) != `{"acked":true}` {
		t.Fatalf("acknowledged prefix missing: %+v", records)
	}
}

func TestRecoverySyncFailureFailsOpen(t *testing.T) {
	path := testPath(t)
	j := openTest(t, path, Options{})
	mustAppendBatch(t, j, []byte(`{"complete":true}`), []byte(`{"torn":true}`))
	closeJournal(t, j)
	if err := os.Truncate(path, int64(headerSize)+3); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	h := hooks{sync: func(*os.File) error { return errors.New("sync boom") }}
	if _, err := openWithHooks(path, Options{}, h); err == nil {
		t.Fatal("Open succeeded when truncation sync failed")
	}
}
