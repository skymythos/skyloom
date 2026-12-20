package transcriptstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

// SanitizerFunc redacts credentials or normalizes a record prior to compression and persistence.
type SanitizerFunc func(EventRecord) (EventRecord, error)

// WriterConfig configures a single-writer streaming zstd transcript writer.
type WriterConfig struct {
	Key                         CorrelationKey
	BlobSink                    BlobSink
	IndexStore                  IndexStore
	MaxCompressedSegmentBytes   int
	MaxUncompressedSegmentBytes int
	MaxRecordBytes              int
	CASInlineThresholdBytes     int
	StartSeq                    uint64
	StartSegIndex               int
	AllowMonotonicSeq           bool
	Sanitize                    SanitizerFunc
	Clock                       func() time.Time
}

var zstdStreamEncoderPool sync.Pool

func acquireStreamEncoder(dst *bytes.Buffer) (*zstd.Encoder, error) {
	if cached := zstdStreamEncoderPool.Get(); cached != nil {
		enc := cached.(*zstd.Encoder)
		enc.Reset(dst)
		return enc, nil
	}
	return zstd.NewWriter(dst, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1))
}

func releaseStreamEncoder(enc *zstd.Encoder) {
	if enc == nil {
		return
	}
	enc.Reset(nil)
	zstdStreamEncoderPool.Put(enc)
}

// StreamWriter streams sanitized transcript records into zstd chunks and executes a strict
// two-phase commit: BlobSink.PutSegment first, followed by writer_epoch-fenced IndexStore.CommitSegment.
type StreamWriter struct {
	cfg WriterConfig

	mu           sync.Mutex
	closed       bool
	poisoned     bool
	nextSeq      uint64
	segIndex     int
	segSeqStart  uint64
	segSeqEnd    uint64
	segCount     int
	segRawBytes  int64
	segStartedAt time.Time
	buf          bytes.Buffer
	encoder      *zstd.Encoder
}

// NewStreamWriter validates cfg and initializes an active StreamWriter.
func NewStreamWriter(cfg WriterConfig) (*StreamWriter, error) {
	if err := validateWriterConfig(&cfg); err != nil {
		return nil, err
	}
	return &StreamWriter{
		cfg:      cfg,
		nextSeq:  cfg.StartSeq + 1,
		segIndex: cfg.StartSegIndex,
	}, nil
}

func validateWriterConfig(cfg *WriterConfig) error {
	if err := cfg.Key.Validate(); err != nil {
		return err
	}
	if cfg.BlobSink == nil {
		return fmt.Errorf("%w: BlobSink is required", ErrInvalidArgument)
	}
	if cfg.IndexStore == nil {
		return fmt.Errorf("%w: IndexStore is required", ErrInvalidArgument)
	}
	if cfg.StartSegIndex < 0 {
		return fmt.Errorf("%w: StartSegIndex must be non-negative", ErrInvalidArgument)
	}
	if cfg.MaxCompressedSegmentBytes <= 0 {
		cfg.MaxCompressedSegmentBytes = DefaultMaxCompressedSegmentBytes
	}
	if cfg.MaxUncompressedSegmentBytes <= 0 {
		cfg.MaxUncompressedSegmentBytes = DefaultMaxUncompressedSegmentBytes
	}
	if cfg.MaxRecordBytes <= 0 {
		cfg.MaxRecordBytes = DefaultMaxRecordBytes
	}
	if cfg.CASInlineThresholdBytes == 0 {
		cfg.CASInlineThresholdBytes = DefaultCASInlineThresholdBytes
	}
	if cfg.Clock == nil {
		cfg.Clock = func() time.Time { return time.Now().UTC() }
	}
	return nil
}

// Append sanitizes, assigns/verifies sequence numbers, encodes rec into the active zstd chunk,
// and flushes to S3 + IndexStore if the segment threshold is reached.
func (w *StreamWriter) Append(ctx context.Context, rec EventRecord) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.checkWritableLocked(); err != nil {
		return 0, err
	}
	prepared, err := w.prepareAndOffloadLocked(ctx, rec)
	if err != nil {
		return 0, err
	}
	if err := w.ensureEncoderLocked(prepared.ObservedAt); err != nil {
		return 0, err
	}
	written, err := encodeFrame(w.encoder, prepared, w.cfg.MaxRecordBytes)
	if err != nil {
		w.poisoned = true
		return 0, err
	}
	w.recordFrameStatsLocked(prepared.Seq, written)

	if w.shouldRotateLocked() {
		if err := w.flushActiveSegmentLocked(ctx); err != nil {
			return 0, err
		}
	}
	return prepared.Seq, nil
}

// Flush closes and commits the currently buffered segment if it contains any records.
func (w *StreamWriter) Flush(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.checkWritableLocked(); err != nil {
		return err
	}
	return w.flushActiveSegmentLocked(ctx)
}

// Close flushes remaining buffered records and seals the writer. Close is idempotent.
func (w *StreamWriter) Close(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}
	w.closed = true
	if w.poisoned {
		if w.encoder != nil {
			_ = w.encoder.Close()
			w.encoder = nil
		}
		return ErrWriterPoisoned
	}
	return w.flushActiveSegmentLocked(ctx)
}

func (w *StreamWriter) checkWritableLocked() error {
	if w.closed {
		return ErrWriterClosed
	}
	if w.poisoned {
		return ErrWriterPoisoned
	}
	return nil
}

func (w *StreamWriter) prepareAndOffloadLocked(ctx context.Context, rec EventRecord) (EventRecord, error) {
	prepared, err := w.prepareRecordLocked(rec)
	if err != nil {
		return EventRecord{}, err
	}
	if w.cfg.MaxRecordBytes > 0 && len(prepared.Payload) > w.cfg.MaxRecordBytes {
		return EventRecord{}, fmt.Errorf("%w: payload size %d exceeds max %d", ErrRecordTooLarge, len(prepared.Payload), w.cfg.MaxRecordBytes)
	}
	if w.cfg.CASInlineThresholdBytes <= 0 || len(prepared.Payload) <= w.cfg.CASInlineThresholdBytes {
		return prepared, nil
	}
	ptrPayload, err := offloadLargePayload(ctx, w.cfg.BlobSink, w.cfg.Key.WorkspaceID, prepared.Payload)
	if err != nil {
		return EventRecord{}, err
	}
	prepared.Payload = ptrPayload
	return prepared, nil
}

func (w *StreamWriter) prepareRecordLocked(rec EventRecord) (EventRecord, error) {
	if err := w.assignAndValidateSeq(&rec); err != nil {
		return EventRecord{}, err
	}
	if rec.ObservedAt.IsZero() {
		rec.ObservedAt = w.cfg.Clock()
	} else {
		rec.ObservedAt = rec.ObservedAt.UTC()
	}
	if w.cfg.Sanitize == nil {
		return rec, nil
	}
	sanitized, err := w.cfg.Sanitize(rec)
	if err != nil {
		return EventRecord{}, fmt.Errorf("transcriptstore: sanitize record seq %d: %w", rec.Seq, err)
	}
	sanitized.Seq = rec.Seq
	if sanitized.ObservedAt.IsZero() {
		sanitized.ObservedAt = rec.ObservedAt
	}
	return sanitized, nil
}

func (w *StreamWriter) assignAndValidateSeq(rec *EventRecord) error {
	if rec.Seq == 0 {
		rec.Seq = w.nextSeq
		return nil
	}
	if w.cfg.AllowMonotonicSeq {
		if rec.Seq < w.nextSeq {
			return fmt.Errorf("%w: expected seq >= %d, got %d", ErrSequenceOutOfOrder, w.nextSeq, rec.Seq)
		}
		return nil
	}
	if rec.Seq != w.nextSeq {
		return fmt.Errorf("%w: expected seq %d, got %d", ErrSequenceOutOfOrder, w.nextSeq, rec.Seq)
	}
	return nil
}

func (w *StreamWriter) ensureEncoderLocked(startedAt time.Time) error {
	if w.encoder != nil {
		return nil
	}
	w.buf.Reset()
	enc, err := acquireStreamEncoder(&w.buf)
	if err != nil {
		return fmt.Errorf("transcriptstore: init zstd writer: %w", err)
	}
	w.encoder = enc
	w.segStartedAt = startedAt
	w.segSeqStart = 0
	w.segSeqEnd = 0
	w.segCount = 0
	w.segRawBytes = 0
	return nil
}

func (w *StreamWriter) recordFrameStatsLocked(seq uint64, rawBytes int) {
	w.nextSeq = seq + 1
	if w.segCount == 0 {
		w.segSeqStart = seq
	}
	w.segSeqEnd = seq
	w.segCount++
	w.segRawBytes += int64(rawBytes)
}

func (w *StreamWriter) shouldRotateLocked() bool {
	if w.segCount == 0 {
		return false
	}
	return w.buf.Len() >= w.cfg.MaxCompressedSegmentBytes || w.segRawBytes >= int64(w.cfg.MaxUncompressedSegmentBytes)
}

func (w *StreamWriter) flushActiveSegmentLocked(ctx context.Context) error {
	if w.encoder == nil || w.segCount == 0 {
		return nil
	}
	if err := w.encoder.Close(); err != nil {
		w.poisoned = true
		w.encoder = nil
		return fmt.Errorf("transcriptstore: finalize zstd segment: %w", err)
	}
	releaseStreamEncoder(w.encoder)
	w.encoder = nil

	compressed := bytes.Clone(w.buf.Bytes())
	sum := sha256.Sum256(compressed)
	objectKey := w.cfg.Key.SegmentObjectKey(w.segStartedAt, w.segIndex)
	meta := SegmentMeta{
		Key:               w.cfg.Key,
		SegIndex:          w.segIndex,
		SeqStart:          w.segSeqStart,
		SeqEnd:            w.segSeqEnd,
		ObjectKey:         objectKey,
		ByteLength:        int64(len(compressed)),
		UncompressedBytes: w.segRawBytes,
		RecordCount:       w.segCount,
		SHA256:            hex.EncodeToString(sum[:]),
	}

	// Strict two-phase commit: S3 blob MUST succeed before writing any Claim Check index row.
	if err := w.cfg.BlobSink.PutSegment(ctx, objectKey, compressed); err != nil {
		w.poisoned = true
		return fmt.Errorf("transcriptstore: put segment %s: %w", objectKey, err)
	}
	if err := w.cfg.IndexStore.CommitSegment(ctx, meta); err != nil {
		w.poisoned = true
		return fmt.Errorf("transcriptstore: commit index %s: %w", objectKey, err)
	}

	w.segIndex++
	w.resetSegmentStateLocked()
	return nil
}

func (w *StreamWriter) resetSegmentStateLocked() {
	w.buf.Reset()
	w.segSeqStart = 0
	w.segSeqEnd = 0
	w.segCount = 0
	w.segRawBytes = 0
}
