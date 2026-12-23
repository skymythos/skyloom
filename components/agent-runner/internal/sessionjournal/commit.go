package sessionjournal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

func (j *Journal) commitLoop() {
	defer close(j.done)
	for {
		group, stop := j.collectGroup()
		if stop {
			break
		}
		if len(group) == 0 {
			continue
		}
		j.commitGroup(group)
	}
	j.shutdown()
}

func (j *Journal) collectGroup() ([]*appendRequest, bool) {
	j.mu.Lock()
	for len(j.pending) == 0 {
		if j.poison != nil {
			j.mu.Unlock()
			return nil, true
		}
		if j.state == stateClosing {
			j.mu.Unlock()
			return nil, true
		}
		j.mu.Unlock()
		<-j.wake
		j.mu.Lock()
	}
	if j.poison != nil {
		pending := j.poisonLocked(j.poison)
		err := j.poison
		j.mu.Unlock()
		failRequests(pending, err)
		return nil, true
	}
	j.waitGroupWindowLocked()
	if j.poison != nil {
		pending := j.poisonLocked(j.poison)
		err := j.poison
		j.mu.Unlock()
		failRequests(pending, err)
		return nil, true
	}
	group := j.takeGroupLocked()
	j.mu.Unlock()
	return group, false
}

func (j *Journal) waitGroupWindowLocked() {
	if j.opts.DisableGroupWait || j.opts.GroupCommitWindow <= 0 {
		return
	}
	deadline := time.Now().Add(j.opts.GroupCommitWindow)
	for j.shouldWaitLocked(deadline) {
		remaining := time.Until(deadline)
		j.mu.Unlock()
		timer := time.NewTimer(remaining)
		select {
		case <-j.wake:
			timer.Stop()
		case <-timer.C:
		}
		j.mu.Lock()
	}
}

func (j *Journal) shouldWaitLocked(deadline time.Time) bool {
	return j.poison == nil &&
		j.state == stateOpen &&
		j.pendingBytes < int64(j.opts.MaxGroupBytes) &&
		time.Now().Before(deadline)
}

func (j *Journal) takeGroupLocked() []*appendRequest {
	if len(j.pending) == 0 {
		return nil
	}
	limit := int64(j.opts.MaxGroupBytes)
	taken := 0
	var bytes int64
	for taken < len(j.pending) {
		req := j.pending[taken]
		if taken > 0 && bytes+req.bytes > limit {
			break
		}
		bytes += req.bytes
		taken++
	}
	group := make([]*appendRequest, taken)
	copy(group, j.pending[:taken])
	for i := 0; i < taken; i++ {
		j.pending[i] = nil
	}
	j.pending = j.pending[taken:]
	if len(j.pending) == 0 {
		j.pending = nil
	}
	j.pendingBytes -= bytes
	return group
}

func (j *Journal) commitGroup(group []*appendRequest) {
	j.mu.Lock()
	firstSeq, startOffset := j.nextSeq, j.endOffset
	j.mu.Unlock()

	buf, positions, count := encodeGroup(group, firstSeq, startOffset)
	if err := j.writeAndSync(buf); err != nil {
		j.fail(group, fmt.Errorf("%w: %w", ErrPoisoned, err))
		return
	}

	j.mu.Lock()
	j.nextSeq = firstSeq + count
	j.endOffset = startOffset + int64(len(buf))
	j.mu.Unlock()
	for i, req := range group {
		req.done <- appendResult{positions: positions[i]}
	}
}

func (j *Journal) writeAndSync(buf []byte) error {
	if err := writeFull(j.file, buf, j.hooks.write); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if err := j.hooks.sync(j.file); err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	return nil
}

func writeFull(f *os.File, buf []byte, write func(*os.File, []byte) (int, error)) error {
	for len(buf) > 0 {
		n, err := write(f, buf)
		if n > 0 {
			buf = buf[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func (j *Journal) fail(group []*appendRequest, err error) {
	j.mu.Lock()
	pending := j.poisonLocked(err)
	j.mu.Unlock()
	failRequests(group, err)
	failRequests(pending, err)
}

func (j *Journal) poisonLocked(err error) []*appendRequest {
	if j.poison == nil {
		j.poison = err
	}
	pending := j.pending
	j.pending = nil
	j.pendingBytes = 0
	return pending
}

func failRequests(reqs []*appendRequest, err error) {
	for _, req := range reqs {
		req.done <- appendResult{err: err}
	}
}

func (j *Journal) shutdown() {
	j.ioMu.Lock()
	defer j.ioMu.Unlock()

	j.mu.Lock()
	poison := j.poison
	j.mu.Unlock()

	dataCloseErr := j.file.Close()
	unlockErr := unlockFile(j.lock)
	lockCloseErr := j.lock.Close()

	j.mu.Lock()
	j.state = stateClosed
	j.closeErr = errors.Join(poison, unlockErr, lockCloseErr, dataCloseErr)
	j.mu.Unlock()
}
