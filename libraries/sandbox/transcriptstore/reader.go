package transcriptstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"slices"
)

// Replay streams segments from sink in monotonic order, skips segments strictly before fromSeq,
// verifies SHA-256 and per-frame CRC32C checksums, enforces monotonic sequence continuity, and invokes fn.
func Replay(
	ctx context.Context,
	sink BlobSink,
	segments []SegmentMeta,
	fromSeq uint64,
	maxRecordBytes int,
	fn func(EventRecord) error,
) error {
	if sink == nil || fn == nil {
		return fmt.Errorf("%w: sink and callback are required", ErrInvalidArgument)
	}
	if maxRecordBytes <= 0 {
		maxRecordBytes = DefaultMaxRecordBytes
	}
	ordered := sortSegments(segments)
	var lastSeq uint64
	for _, seg := range ordered {
		if fromSeq > 0 && seg.SeqEnd < fromSeq {
			continue
		}
		nextLast, err := replayOneSegment(ctx, sink, seg, fromSeq, lastSeq, maxRecordBytes, fn)
		if err != nil {
			return err
		}
		lastSeq = nextLast
	}
	return nil
}

func sortSegments(segments []SegmentMeta) []SegmentMeta {
	ordered := slices.Clone(segments)
	slices.SortFunc(ordered, func(a, b SegmentMeta) int {
		if a.SeqStart != b.SeqStart {
			if a.SeqStart < b.SeqStart {
				return -1
			}
			return 1
		}
		return a.SegIndex - b.SegIndex
	})
	return ordered
}

func replayOneSegment(
	ctx context.Context,
	sink BlobSink,
	seg SegmentMeta,
	fromSeq uint64,
	lastSeq uint64,
	maxRecordBytes int,
	fn func(EventRecord) error,
) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return lastSeq, err
	}
	rc, err := sink.GetSegment(ctx, seg.ObjectKey)
	if err != nil {
		return lastSeq, err
	}
	defer func() { _ = rc.Close() }()

	hasher := sha256.New()
	dec, err := acquireStreamDecoder(io.TeeReader(rc, hasher))
	if err != nil {
		return lastSeq, fmt.Errorf("transcriptstore: open zstd reader %s: %w", seg.ObjectKey, err)
	}
	defer releaseStreamDecoder(dec)

	lastSeq, err = streamSegmentFrames(dec, fromSeq, lastSeq, maxRecordBytes, fn)
	if err != nil {
		return lastSeq, err
	}
	return lastSeq, verifySegmentDigest(rc, hasher, seg)
}

func streamSegmentFrames(
	r io.Reader,
	fromSeq uint64,
	lastSeq uint64,
	maxRecordBytes int,
	fn func(EventRecord) error,
) (uint64, error) {
	for {
		rec, err := decodeNextFrame(r, maxRecordBytes)
		if errors.Is(err, io.EOF) {
			return lastSeq, nil
		}
		if err != nil {
			return lastSeq, err
		}
		if rec.Seq <= lastSeq {
			return lastSeq, fmt.Errorf("%w: duplicate or non-monotonic seq %d after %d", ErrSequenceOutOfOrder, rec.Seq, lastSeq)
		}
		lastSeq = rec.Seq
		if rec.Seq < fromSeq {
			continue
		}
		if err := fn(rec); err != nil {
			return lastSeq, err
		}
	}
}

func verifySegmentDigest(rc io.Reader, hasher hash.Hash, seg SegmentMeta) error {
	// Drain any trailing zstd frame padding bytes before finalizing SHA-256.
	if _, err := io.Copy(io.Discard, io.TeeReader(rc, hasher)); err != nil {
		return fmt.Errorf("%w: drain segment tail %s: %w", ErrCorruptSegment, seg.ObjectKey, err)
	}
	if seg.SHA256 == "" {
		return nil
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != seg.SHA256 {
		return fmt.Errorf("%w: sha256 mismatch for %s (got %s want %s)", ErrCorruptSegment, seg.ObjectKey, actual, seg.SHA256)
	}
	return nil
}
