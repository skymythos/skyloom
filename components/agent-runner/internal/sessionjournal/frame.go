package sessionjournal

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
)

const (
	frameMagic    uint32 = 0x534A4E4C // "SJNL"
	formatVersion uint16 = 1
	headerSize           = 44
	headerCRCSize        = 4
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// frame layout (big endian):
//
//	0  magic          4
//	4  version        2
//	6  header size    2
//	8  sequence       8
//	16 batch id       8
//	24 batch count    4
//	28 batch index    4
//	32 payload len    4
//	36 payload crc32c 4
//	40 header crc32c  4
type frameHeader struct {
	version    uint16
	headerSize uint16
	sequence   uint64
	batchID    uint64
	batchCount uint32
	batchIndex uint32
	payloadLen uint32
	payloadCRC uint32
}

func decodeHeader(raw []byte) (frameHeader, error) {
	if len(raw) < headerSize {
		return frameHeader{}, fmt.Errorf("%w: short header", ErrCorrupt)
	}
	if binary.BigEndian.Uint32(raw[0:4]) != frameMagic {
		return frameHeader{}, fmt.Errorf("%w: bad magic", ErrCorrupt)
	}
	version := binary.BigEndian.Uint16(raw[4:6])
	if version != formatVersion {
		return frameHeader{}, fmt.Errorf("%w: %d", ErrUnsupportedVersion, version)
	}
	h := frameHeader{
		version:    version,
		headerSize: binary.BigEndian.Uint16(raw[6:8]),
		sequence:   binary.BigEndian.Uint64(raw[8:16]),
		batchID:    binary.BigEndian.Uint64(raw[16:24]),
		batchCount: binary.BigEndian.Uint32(raw[24:28]),
		batchIndex: binary.BigEndian.Uint32(raw[28:32]),
		payloadLen: binary.BigEndian.Uint32(raw[32:36]),
		payloadCRC: binary.BigEndian.Uint32(raw[36:40]),
	}
	if h.headerSize != headerSize {
		return frameHeader{}, fmt.Errorf("%w: header size %d", ErrCorrupt, h.headerSize)
	}
	want := binary.BigEndian.Uint32(raw[40:44])
	got := crc32.Checksum(raw[:headerSize-headerCRCSize], crcTable)
	if want != got {
		return frameHeader{}, fmt.Errorf("%w: header checksum", ErrCorrupt)
	}
	return h, nil
}

func fillHeader(dst []byte, seq, batchID uint64, count, index uint32, payload []byte) {
	binary.BigEndian.PutUint32(dst[0:4], frameMagic)
	binary.BigEndian.PutUint16(dst[4:6], formatVersion)
	binary.BigEndian.PutUint16(dst[6:8], headerSize)
	binary.BigEndian.PutUint64(dst[8:16], seq)
	binary.BigEndian.PutUint64(dst[16:24], batchID)
	binary.BigEndian.PutUint32(dst[24:28], count)
	binary.BigEndian.PutUint32(dst[28:32], index)
	binary.BigEndian.PutUint32(dst[32:36], checkedUint32(len(payload)))
	binary.BigEndian.PutUint32(dst[36:40], crc32.Checksum(payload, crcTable))
	binary.BigEndian.PutUint32(dst[40:44], crc32.Checksum(dst[:headerSize-headerCRCSize], crcTable))
}

func checkedUint32(value int) uint32 {
	if value < 0 || uint64(value) > math.MaxUint32 {
		panic("sessionjournal: value exceeds uint32")
	}
	return uint32(value)
}

func encodeGroup(group []*appendRequest, firstSeq uint64, startOffset int64) ([]byte, [][]RecordPosition, uint64) {
	total := 0
	for _, req := range group {
		for _, payload := range req.payloads {
			total += headerSize + len(payload)
		}
	}
	buf := make([]byte, 0, total)
	positions := make([][]RecordPosition, len(group))
	seq := firstSeq
	offset := startOffset
	for gi, req := range group {
		positions[gi] = make([]RecordPosition, len(req.payloads))
		batchID := seq
		count := checkedUint32(len(req.payloads))
		var index uint32
		for _, payload := range req.payloads {
			positions[gi][index] = RecordPosition{Sequence: seq, Offset: offset}
			var header [headerSize]byte
			fillHeader(header[:], seq, batchID, count, index, payload)
			buf = append(buf, header[:]...)
			buf = append(buf, payload...)
			seq++
			index++
			offset += int64(headerSize) + int64(len(payload))
		}
	}
	return buf, positions, seq - firstSeq
}

// readFrame returns (header, payload, partial, error). partial is true when
// the file ended in the middle of a frame, which callers treat as a torn tail.
func readFrame(r *bufio.Reader, maxRecordBytes int) (frameHeader, []byte, bool, error) {
	raw, partial, err := readRawHeader(r)
	if err != nil {
		return frameHeader{}, nil, partial, err
	}
	h, err := decodeHeader(raw[:])
	if err != nil {
		return frameHeader{}, nil, false, err
	}
	if int64(h.payloadLen) > int64(maxRecordBytes) {
		return h, nil, false, fmt.Errorf("%w: %d bytes", ErrRecordTooLarge, h.payloadLen)
	}
	payload, partial, err := readPayload(r, h.payloadLen)
	if err != nil {
		return h, nil, partial, err
	}
	if got := crc32.Checksum(payload, crcTable); got != h.payloadCRC {
		return h, nil, false, fmt.Errorf("%w: payload checksum at sequence %d", ErrCorrupt, h.sequence)
	}
	return h, payload, false, nil
}

func readRawHeader(r *bufio.Reader) ([headerSize]byte, bool, error) {
	var raw [headerSize]byte
	n, err := io.ReadFull(r, raw[:])
	if err == nil {
		return raw, false, nil
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return raw, true, err
	}
	if errors.Is(err, io.EOF) && n == 0 {
		return raw, false, io.EOF
	}
	return raw, false, err
}

func readPayload(r *bufio.Reader, size uint32) ([]byte, bool, error) {
	payload := make([]byte, size)
	if len(payload) == 0 {
		return payload, false, nil
	}
	if _, err := io.ReadFull(r, payload); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return nil, true, io.ErrUnexpectedEOF
		}
		return nil, false, err
	}
	return payload, false, nil
}

type batchTracker struct {
	active bool
	id     uint64
	count  uint32
	index  uint32
	bytes  int64
}

func (b *batchTracker) add(h frameHeader, expected uint64, opts Options) error {
	if h.sequence != expected {
		return fmt.Errorf("%w: got sequence %d, want %d", ErrSequenceGap, h.sequence, expected)
	}
	if int64(h.payloadLen) > int64(opts.MaxRecordBytes) {
		return fmt.Errorf("%w: %d bytes", ErrRecordTooLarge, h.payloadLen)
	}
	if err := b.addBatchHeader(h, opts); err != nil {
		return err
	}
	b.bytes += int64(h.payloadLen)
	if b.bytes > int64(opts.MaxBatchBytes) {
		return fmt.Errorf("%w: %d payload bytes", ErrBatchTooLarge, b.bytes)
	}
	b.index = h.batchIndex
	if h.batchIndex+1 == h.batchCount {
		b.active = false
	}
	return nil
}

func (b *batchTracker) addBatchHeader(h frameHeader, opts Options) error {
	if h.batchIndex == 0 {
		return b.startBatch(h, opts)
	}
	return b.continueBatch(h)
}

func (b *batchTracker) startBatch(h frameHeader, opts Options) error {
	if b.active {
		return fmt.Errorf("%w: new batch at sequence %d before previous batch completed",
			ErrCorrupt, h.sequence)
	}
	if h.batchCount == 0 || h.batchIndex >= h.batchCount {
		return fmt.Errorf("%w: invalid batch count %d", ErrCorrupt, h.batchCount)
	}
	if h.batchID != h.sequence {
		return fmt.Errorf("%w: batch id %d for sequence %d", ErrCorrupt, h.batchID, h.sequence)
	}
	if int64(h.batchCount) > int64(opts.MaxBatchRecords) {
		return fmt.Errorf("%w: %d records", ErrBatchTooLarge, h.batchCount)
	}
	b.active = true
	b.id = h.batchID
	b.count = h.batchCount
	b.index = 0
	b.bytes = 0
	return nil
}

func (b *batchTracker) continueBatch(h frameHeader) error {
	if !b.active || h.batchID != b.id || h.batchCount != b.count || h.batchIndex != b.index+1 {
		return fmt.Errorf("%w: batch continuity at sequence %d", ErrCorrupt, h.sequence)
	}
	if h.batchIndex >= h.batchCount {
		return fmt.Errorf("%w: batch index %d >= %d", ErrCorrupt, h.batchIndex, h.batchCount)
	}
	return nil
}

func (j *Journal) recover() error {
	if _, err := j.file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("sessionjournal: seek: %w", err)
	}
	reader := bufio.NewReaderSize(j.file, 64*1024)
	var tracker batchTracker
	var expected uint64
	var offset, committedEnd int64
	var committedSeq uint64
	for {
		h, _, partial, err := readFrame(reader, j.opts.MaxRecordBytes)
		if err != nil {
			if partial {
				return j.finishRecovery(committedEnd, committedSeq)
			}
			if errors.Is(err, io.EOF) {
				return j.finishCleanTail(tracker, offset, expected, committedEnd, committedSeq)
			}
			return err
		}
		if err := tracker.add(h, expected, j.opts); err != nil {
			return err
		}
		offset += int64(headerSize) + int64(h.payloadLen)
		expected++
		if !tracker.active {
			committedEnd = offset
			committedSeq = expected
		}
	}
}

func (j *Journal) finishCleanTail(tracker batchTracker, offset int64, seq uint64, committedEnd int64, committedSeq uint64) error {
	if tracker.active {
		return j.finishRecovery(committedEnd, committedSeq)
	}
	return j.finishRecovery(offset, seq)
}

func (j *Journal) finishRecovery(end int64, seq uint64) error {
	info, err := j.file.Stat()
	if err != nil {
		return fmt.Errorf("sessionjournal: stat: %w", err)
	}
	if info.Size() < end {
		return fmt.Errorf("%w: file shrank during recovery", ErrCorrupt)
	}
	if info.Size() > end {
		if err := j.file.Truncate(end); err != nil {
			return fmt.Errorf("sessionjournal: truncate torn tail: %w", err)
		}
		if err := j.hooks.sync(j.file); err != nil {
			return fmt.Errorf("sessionjournal: sync truncated tail: %w", err)
		}
	}
	if _, err := j.file.Seek(0, io.SeekEnd); err != nil {
		return fmt.Errorf("sessionjournal: seek end: %w", err)
	}
	j.nextSeq = seq
	j.endOffset = end
	return nil
}

// Replay calls fn for every record with sequence >= fromSequence in order.
func (j *Journal) Replay(fromSequence uint64, fn func(Record) error) error {
	if fn == nil {
		return errors.New("sessionjournal: nil replay callback")
	}
	return j.walk(fromSequence, 0, fn)
}

// Read returns records with sequence >= fromSequence, up to limit records.
// A limit <= 0 means no limit.
func (j *Journal) Read(fromSequence uint64, limit int) ([]Record, error) {
	records := make([]Record, 0)
	err := j.walk(fromSequence, limit, func(record Record) error {
		records = append(records, record)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

func (j *Journal) walk(fromSequence uint64, limit int, fn func(Record) error) error {
	j.ioMu.RLock()
	defer j.ioMu.RUnlock()

	j.mu.Lock()
	if j.poison != nil {
		err := j.poison
		j.mu.Unlock()
		return err
	}
	if j.state == stateClosed {
		j.mu.Unlock()
		return ErrClosed
	}
	end, next := j.endOffset, j.nextSeq
	j.mu.Unlock()

	if fromSequence > next {
		return fmt.Errorf("%w: requested %d, next is %d", ErrSequenceGap, fromSequence, next)
	}
	if fromSequence == next {
		return nil
	}
	return j.scanReplay(fromSequence, limit, end, fn)
}

func (j *Journal) scanReplay(fromSequence uint64, limit int, end int64, fn func(Record) error) error {
	reader := bufio.NewReaderSize(io.NewSectionReader(j.file, 0, end), 64*1024)
	var tracker batchTracker
	var expected uint64
	var offset int64
	visited := 0
	for offset < end {
		h, payload, err := j.readReplayFrame(reader, &tracker, expected)
		if err != nil {
			return err
		}
		recordOffset := offset
		offset += int64(headerSize) + int64(h.payloadLen)
		expected++
		emitted, err := emitReplayRecord(h, payload, recordOffset, fromSequence, fn)
		if err != nil {
			return err
		}
		if emitted {
			visited++
		}
		if limit > 0 && visited >= limit {
			return nil
		}
	}
	if offset != end {
		return fmt.Errorf("%w: replay ended at %d, want %d", ErrCorrupt, offset, end)
	}
	return nil
}

func (j *Journal) readReplayFrame(reader *bufio.Reader, tracker *batchTracker, expected uint64) (frameHeader, []byte, error) {
	h, payload, partial, err := readFrame(reader, j.opts.MaxRecordBytes)
	if err != nil {
		if partial {
			return frameHeader{}, nil, fmt.Errorf("%w: truncated replay record", ErrCorrupt)
		}
		return frameHeader{}, nil, err
	}
	if err := tracker.add(h, expected, j.opts); err != nil {
		return frameHeader{}, nil, err
	}
	return h, payload, nil
}

func emitReplayRecord(h frameHeader, payload []byte, offset int64, fromSequence uint64, fn func(Record) error) (bool, error) {
	if h.sequence < fromSequence {
		return false, nil
	}
	record := Record{Sequence: h.sequence, Offset: offset, Payload: payload}
	if err := fn(record); err != nil {
		return false, err
	}
	return true, nil
}
