package transcriptstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
)

const (
	maxCASPreviewBytes = 512
	// MaxCASObjectBytes bounds raw and decompressed CAS/segment reads (64 MiB).
	MaxCASObjectBytes = 64 << 20
)

var (
	zstdOneShotEncoderPool sync.Pool
	zstdStreamDecoderPool  sync.Pool
)

func acquireOneShotEncoder() (*zstd.Encoder, error) {
	if cached := zstdOneShotEncoderPool.Get(); cached != nil {
		return cached.(*zstd.Encoder), nil
	}
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1))
}

func releaseOneShotEncoder(enc *zstd.Encoder) {
	if enc != nil {
		zstdOneShotEncoderPool.Put(enc)
	}
}

func acquireStreamDecoder(r io.Reader) (*zstd.Decoder, error) {
	if cached := zstdStreamDecoderPool.Get(); cached != nil {
		dec := cached.(*zstd.Decoder)
		if err := dec.Reset(r); err == nil {
			return dec, nil
		}
		dec.Close()
	}
	return zstd.NewReader(r, zstd.WithDecoderMaxMemory(MaxCASObjectBytes), zstd.WithDecoderConcurrency(1))
}

func releaseStreamDecoder(dec *zstd.Decoder) {
	if dec == nil {
		return
	}
	if err := dec.Reset(nil); err != nil {
		dec.Close()
		return
	}
	zstdStreamDecoderPool.Put(dec)
}

// CASPointerPayload replaces oversized inline event payloads (> CASInlineThresholdBytes)
// inside .journal.zst segment frames after the immutable zstd object is stored in S3 CAS.
type CASPointerPayload struct {
	CASRef        string `json:"cas_ref"`
	CASObjectKey  string `json:"cas_object_key"`
	OriginalBytes int    `json:"original_bytes"`
	ContentSHA256 string `json:"content_sha256"`
	Encoding      string `json:"encoding"`
	Preview       string `json:"preview,omitempty"`
}

func offloadLargePayload(ctx context.Context, sink BlobSink, workspaceID string, payload []byte) (json.RawMessage, error) {
	if sink == nil {
		return nil, fmt.Errorf("%w: BlobSink is required for CAS offload", ErrInvalidArgument)
	}
	ws := strings.TrimSpace(workspaceID)
	if ws == "" || strings.Contains(ws, "/") || strings.Contains(ws, "..") {
		return nil, fmt.Errorf("%w: invalid workspace identifier %q", ErrInvalidArgument, workspaceID)
	}
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])
	objectKey := fmt.Sprintf("cas/%s/sha256/%s.zst", ws, hexSum)
	compressed, err := compressZstdBytes(payload)
	if err != nil {
		return nil, err
	}
	if err := sink.PutSegment(ctx, objectKey, compressed); err != nil {
		return nil, fmt.Errorf("transcriptstore: put CAS object %s: %w", objectKey, err)
	}
	ptr := CASPointerPayload{
		CASRef:        objectKey,
		CASObjectKey:  objectKey,
		OriginalBytes: len(payload),
		ContentSHA256: hexSum,
		Encoding:      "zstd",
		Preview:       utf8SafePreview(payload, maxCASPreviewBytes),
	}
	rawPtr, err := json.Marshal(ptr)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(rawPtr), nil
}

// ReadCASOrSegment resolves either a CAS object key (cas/...zst), JSON CASPointerPayload, or raw segment key
// from BlobSink, transparently zstd-decompressing and verifying content digest when present.
func ReadCASOrSegment(ctx context.Context, sink BlobSink, refOrPayload string) ([]byte, error) {
	if sink == nil {
		return nil, fmt.Errorf("%w: BlobSink is required", ErrInvalidArgument)
	}
	objectKey, expectedSHA, encoding, err := parseCASReference(refOrPayload)
	if err != nil {
		return nil, err
	}
	rc, err := sink.GetSegment(ctx, objectKey)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(rc, MaxCASObjectBytes+1))
	_ = rc.Close()
	if readErr != nil {
		return nil, readErr
	}
	if len(raw) > MaxCASObjectBytes {
		return nil, fmt.Errorf("%w: CAS object %s exceeds max size", ErrRecordTooLarge, objectKey)
	}
	decoded, err := decodeCASBytes(raw, objectKey, encoding)
	if err != nil {
		return nil, err
	}
	if expectedSHA != "" {
		sum := sha256.Sum256(decoded)
		if hex.EncodeToString(sum[:]) != strings.ToLower(expectedSHA) {
			return nil, fmt.Errorf("%w: CAS digest mismatch for %s", ErrCorruptSegment, objectKey)
		}
	}
	return decoded, nil
}

func parseCASReference(refOrPayload string) (objectKey, expectedSHA, encoding string, err error) {
	trimmed := strings.TrimSpace(refOrPayload)
	if trimmed == "" {
		return "", "", "", fmt.Errorf("%w: empty content reference", ErrInvalidArgument)
	}
	if strings.HasPrefix(trimmed, "{") {
		var ptr CASPointerPayload
		if err := json.Unmarshal([]byte(trimmed), &ptr); err == nil {
			key := strings.TrimSpace(ptr.CASObjectKey)
			if key == "" {
				key = strings.TrimSpace(ptr.CASRef)
			}
			if key != "" {
				return key, strings.TrimSpace(ptr.ContentSHA256), strings.TrimSpace(ptr.Encoding), nil
			}
		}
	}
	return trimmed, "", "", nil
}

func decodeCASBytes(raw []byte, objectKey, encoding string) ([]byte, error) {
	if encoding != "zstd" && !strings.HasSuffix(objectKey, ".zst") {
		return raw, nil
	}
	dec, err := acquireStreamDecoder(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("transcriptstore: create zstd reader: %w", err)
	}
	defer releaseStreamDecoder(dec)
	out, err := io.ReadAll(io.LimitReader(dec, MaxCASObjectBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: decode zstd CAS %s: %w", ErrCorruptSegment, objectKey, err)
	}
	if len(out) > MaxCASObjectBytes {
		return nil, fmt.Errorf("%w: decoded CAS %s exceeds max size", ErrRecordTooLarge, objectKey)
	}
	return out, nil
}

func compressZstdBytes(raw []byte) ([]byte, error) {
	enc, err := acquireOneShotEncoder()
	if err != nil {
		return nil, fmt.Errorf("transcriptstore: create zstd writer: %w", err)
	}
	defer releaseOneShotEncoder(enc)
	return enc.EncodeAll(raw, make([]byte, 0, len(raw)/2)), nil
}

func utf8SafePreview(raw []byte, maxBytes int) string {
	if len(raw) <= maxBytes {
		return string(raw)
	}
	prefix := raw[:maxBytes]
	for len(prefix) > 0 && !utf8.Valid(prefix) {
		prefix = prefix[:len(prefix)-1]
	}
	return string(prefix)
}
