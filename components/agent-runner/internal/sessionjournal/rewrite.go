package sessionjournal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Rewrite atomically replaces the journal contents with payloads as a fresh
// baseline. It drains appends that started before the call, rejects new
// appends with ErrRewriteInProgress, writes and fsyncs a temporary file,
// renames it over the journal path, fsyncs the directory, and swaps the file
// handle. Sequences restart at 0.
//
// The lock sidecar is held throughout the replacement, including the rename
// and handle swap, so another process cannot open the journal in between.
// Rewrite chunks payloads internally by MaxBatchRecords/MaxBatchBytes; the
// rename makes the whole baseline atomic. An empty payload slice produces an
// empty journal. Any failure poisons the journal.
func (j *Journal) Rewrite(payloads [][]byte) ([]RecordPosition, error) {
	if err := validateRewrite(payloads, j.opts); err != nil {
		return nil, err
	}
	j.rewriteMu.Lock()
	defer j.rewriteMu.Unlock()

	if err := j.startRewrite(); err != nil {
		return nil, err
	}
	j.awaitDrain()
	if err := j.rewriteReady(); err != nil {
		return nil, err
	}
	positions, end, tempName, err := j.writeBaseline(payloads)
	if err != nil {
		return nil, j.abortRewrite(err)
	}
	defer func() { _ = os.Remove(tempName) }()

	if err := j.installBaseline(tempName, uint64(len(payloads)), end); err != nil {
		return nil, j.abortRewrite(err)
	}
	return positions, nil
}

func validateRewrite(payloads [][]byte, opts Options) error {
	for i, payload := range payloads {
		if len(payload) > opts.MaxRecordBytes {
			return fmt.Errorf("%w: payload %d is %d bytes", ErrRecordTooLarge, i, len(payload))
		}
	}
	return nil
}

func (j *Journal) startRewrite() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.poison != nil {
		return j.poison
	}
	if j.state != stateOpen {
		return ErrClosed
	}
	if j.rewriting {
		return ErrRewriteInProgress
	}
	j.rewriting = true
	j.drainCh = nil
	if j.inflight > 0 {
		j.drainCh = make(chan struct{})
	}
	return nil
}

func (j *Journal) awaitDrain() {
	j.mu.Lock()
	ch := j.drainCh
	j.mu.Unlock()
	if ch != nil {
		<-ch
	}
}

// rewriteReady rechecks state after draining appends. A failed in-flight
// append may have poisoned the journal and let the commit loop release the
// lock sidecar; in that case no replacement may touch the path.
func (j *Journal) rewriteReady() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.poison != nil {
		j.rewriting = false
		return j.poison
	}
	if j.state != stateOpen {
		j.rewriting = false
		return ErrClosed
	}
	return nil
}

func (j *Journal) writeBaseline(payloads [][]byte) ([]RecordPosition, int64, string, error) {
	dir := filepath.Dir(j.path)
	temp, err := os.CreateTemp(dir, "."+filepath.Base(j.path)+".rewrite-*")
	if err != nil {
		return nil, 0, "", fmt.Errorf("create rewrite temp: %w", err)
	}
	tempName := temp.Name()
	if err := temp.Chmod(j.opts.FileMode); err != nil {
		return nil, 0, "", fmt.Errorf("chmod rewrite temp: %w", errors.Join(err, temp.Close(), os.Remove(tempName)))
	}
	positions, end, writeErr := writeBaselineFrames(temp, payloads, j.opts, j.hooks)
	closeErr := temp.Close()
	if writeErr != nil {
		return nil, 0, "", errors.Join(writeErr, os.Remove(tempName))
	}
	if closeErr != nil {
		return nil, 0, "", fmt.Errorf("close rewrite temp: %w", errors.Join(closeErr, os.Remove(tempName)))
	}
	return positions, end, tempName, nil
}

func writeBaselineFrames(f *os.File, payloads [][]byte, opts Options, hooks hooks) ([]RecordPosition, int64, error) {
	positions := make([]RecordPosition, len(payloads))
	var seq uint64
	var offset int64
	for start := 0; start < len(payloads); {
		end := rewriteChunkEnd(payloads, start, opts)
		buf, chunkPositions, count := encodeRewriteChunk(payloads[start:end], seq, offset)
		if err := writeFull(f, buf, hooks.write); err != nil {
			return nil, 0, fmt.Errorf("write rewrite temp: %w", err)
		}
		copy(positions[start:end], chunkPositions)
		seq += count
		offset += int64(len(buf))
		start = end
	}
	if err := hooks.sync(f); err != nil {
		return nil, 0, fmt.Errorf("sync rewrite temp: %w", err)
	}
	return positions, offset, nil
}

func rewriteChunkEnd(payloads [][]byte, start int, opts Options) int {
	end := start
	var bytes int64
	for end < len(payloads) && end-start < opts.MaxBatchRecords {
		size := int64(len(payloads[end]))
		if end > start && bytes+size > int64(opts.MaxBatchBytes) {
			break
		}
		bytes += size
		end++
	}
	return end
}

func encodeRewriteChunk(chunk [][]byte, seq uint64, offset int64) ([]byte, []RecordPosition, uint64) {
	buf, positions, count := encodeGroup([]*appendRequest{{payloads: chunk}}, seq, offset)
	return buf, positions[0], count
}

func (j *Journal) installBaseline(tempName string, seq uint64, end int64) error {
	dir := filepath.Dir(j.path)
	j.ioMu.Lock()
	defer j.ioMu.Unlock()

	if err := os.Rename(tempName, j.path); err != nil {
		return fmt.Errorf("rename baseline: %w", err)
	}
	if err := syncDirectory(dir, j.hooks.sync); err != nil {
		return fmt.Errorf("sync baseline directory: %w", err)
	}
	newFile, err := openDataFile(j.path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open rewritten journal: %w", err)
	}
	if err := seekNewBaseline(newFile, end); err != nil {
		_ = newFile.Close()
		return err
	}
	old := j.file
	j.file = newFile
	j.mu.Lock()
	j.nextSeq = seq
	j.endOffset = end
	j.rewriting = false
	j.mu.Unlock()
	_ = old.Close()
	return nil
}

func seekNewBaseline(f *os.File, end int64) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat rewritten journal: %w", err)
	}
	if info.Size() != end {
		return fmt.Errorf("rewritten journal size %d, want %d", info.Size(), end)
	}
	if _, err := f.Seek(end, io.SeekStart); err != nil {
		return fmt.Errorf("seek rewritten journal: %w", err)
	}
	return nil
}

func syncDirectory(dir string, sync func(*os.File) error) error {
	d, err := openDataFile(dir, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return sync(d)
}

func (j *Journal) abortRewrite(cause error) error {
	err := fmt.Errorf("%w: rewrite: %w", ErrPoisoned, cause)
	j.mu.Lock()
	j.rewriting = false
	pending := j.poisonLocked(err)
	j.mu.Unlock()
	failRequests(pending, err)
	j.signal()
	return err
}
