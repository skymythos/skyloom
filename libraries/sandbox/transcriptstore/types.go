// Package transcriptstore implements two-phase zstd-compressed transcript
// segment storage (S3 blob before index pointer) with CRC32C framing,
// monotonic sequence validation, and writer_epoch split-brain fencing.
package transcriptstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	// DefaultMaxCompressedSegmentBytes targets ~4 MiB raw logs at ~10:1 zstd compression.
	DefaultMaxCompressedSegmentBytes = 400 * 1024
	// DefaultMaxUncompressedSegmentBytes caps uncompressed bytes per segment.
	DefaultMaxUncompressedSegmentBytes = 4 * 1024 * 1024
	// DefaultMaxRecordBytes caps an individual encoded transcript record payload.
	DefaultMaxRecordBytes = 4 * 1024 * 1024
	// DefaultMaxHeaderBytes caps an encoded record header metadata JSON object.
	DefaultMaxHeaderBytes = 64 * 1024
	// DefaultCASInlineThresholdBytes offloads record payloads larger than 16 KiB to S3 CAS.
	DefaultCASInlineThresholdBytes = 16 * 1024
)

var (
	// ErrInvalidArgument indicates invalid configuration or arguments.
	ErrInvalidArgument = errors.New("transcriptstore: invalid argument")
	// ErrStaleEpoch indicates a zombie writer attempted to commit with a superseded writer_epoch.
	ErrStaleEpoch = errors.New("transcriptstore: stale writer_epoch")
	// ErrSequenceOutOfOrder indicates a non-monotonic or gapped sequence number.
	ErrSequenceOutOfOrder = errors.New("transcriptstore: sequence out of order")
	// ErrCorruptSegment indicates magic, framing, checksum, or SHA-256 verification failure.
	ErrCorruptSegment = errors.New("transcriptstore: corrupt segment")
	// ErrWriterClosed indicates Append/Flush was called after Close.
	ErrWriterClosed = errors.New("transcriptstore: writer closed")
	// ErrWriterPoisoned indicates a prior two-phase commit failure poisoned the writer.
	ErrWriterPoisoned = errors.New("transcriptstore: writer poisoned")
	// ErrRecordTooLarge indicates a record exceeds MaxRecordBytes.
	ErrRecordTooLarge = errors.New("transcriptstore: record exceeds max size")
	// ErrObjectNotFound indicates the requested transcript segment does not exist in BlobSink.
	ErrObjectNotFound = errors.New("transcriptstore: segment object not found")
)

// CorrelationKey is the five-tuple spine binding every segment to an execution incarnation.
type CorrelationKey struct {
	WorkspaceID        string
	RunID              string
	NodeID             string
	Attempt            int
	WriterEpoch        uint64
	SandboxIncarnation int
}

// Validate checks required correlation identifiers and non-negative counters.
func (k CorrelationKey) Validate() error {
	if strings.TrimSpace(k.WorkspaceID) == "" {
		return fmt.Errorf("%w: workspace_id is required", ErrInvalidArgument)
	}
	if strings.TrimSpace(k.RunID) == "" {
		return fmt.Errorf("%w: run_id is required", ErrInvalidArgument)
	}
	if strings.TrimSpace(k.NodeID) == "" {
		return fmt.Errorf("%w: node_id is required", ErrInvalidArgument)
	}
	if k.Attempt < 0 || k.SandboxIncarnation < 0 {
		return fmt.Errorf("%w: attempt and sandbox_incarnation must be non-negative", ErrInvalidArgument)
	}
	for _, segment := range []string{k.WorkspaceID, k.RunID, k.NodeID} {
		if strings.Contains(segment, "/") || strings.Contains(segment, "..") {
			return fmt.Errorf("%w: identifier %q contains invalid path tokens", ErrInvalidArgument, segment)
		}
	}
	return nil
}

// SegmentObjectKey returns the deterministic epoch-isolated S3 object key for a segment.
func (k CorrelationKey) SegmentObjectKey(date time.Time, segIndex int) string {
	day := date.UTC().Format("2006-01-02")
	return fmt.Sprintf(
		"runs/%s/%s/%s/%s/attempt-%d/epoch-%d-seg-%06d.journal.zst",
		strings.TrimSpace(k.WorkspaceID),
		day,
		strings.TrimSpace(k.RunID),
		strings.TrimSpace(k.NodeID),
		k.Attempt,
		k.WriterEpoch,
		segIndex,
	)
}

// EventRecord is one sanitized transcript record stored inside a compressed segment.
type EventRecord struct {
	Seq        uint64
	ObservedAt time.Time
	Stream     string
	Kind       string
	Payload    json.RawMessage
}

// SegmentMeta is the compact PostgreSQL Claim Check pointer committed after S3 upload succeeds.
type SegmentMeta struct {
	Key               CorrelationKey
	SegIndex          int
	SeqStart          uint64
	SeqEnd            uint64
	ObjectKey         string
	ByteLength        int64
	UncompressedBytes int64
	RecordCount       int
	SHA256            string
}

// BlobSink stores and retrieves immutable zstd-compressed segment objects (for example S3).
type BlobSink interface {
	PutSegment(ctx context.Context, objectKey string, body []byte) error
	GetSegment(ctx context.Context, objectKey string) (io.ReadCloser, error)
	HeadObject(ctx context.Context, objectKey string) (int64, bool, error)
}

// IndexStore persists Claim Check segment pointers under writer_epoch CAS fencing.
type IndexStore interface {
	CommitSegment(ctx context.Context, meta SegmentMeta) error
	ListSegments(ctx context.Context, workspaceID, runID, nodeID string, attempt int) ([]SegmentMeta, error)
}
