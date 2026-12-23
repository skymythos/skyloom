package transcriptstore

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"time"
)

const frameHeaderSize = 28

var (
	frameMagic = [4]byte{'F', 'T', 'S', '1'}
	crcTable   = crc32.MakeTable(crc32.Castagnoli)
)

type frameMeta struct {
	Stream string `json:"stream,omitempty"`
	Kind   string `json:"kind,omitempty"`
}

// encodeFrame writes one self-contained CRC32C-checked transcript frame:
// [Magic 4B][Seq 8B][ObservedUnixNano 8B][MetaLen 4B][PayloadLen 4B][MetaJSON][Payload][CRC32C 4B].
func encodeFrame(w io.Writer, rec EventRecord, maxRecordBytes int) (int, error) {
	metaBytes, err := json.Marshal(frameMeta{Stream: rec.Stream, Kind: rec.Kind})
	if err != nil {
		return 0, fmt.Errorf("transcriptstore: marshal frame header: %w", err)
	}
	if len(metaBytes) > DefaultMaxHeaderBytes {
		return 0, fmt.Errorf("%w: metadata size %d", ErrRecordTooLarge, len(metaBytes))
	}
	if len(rec.Payload) > maxRecordBytes {
		return 0, fmt.Errorf("%w: payload size %d exceeds %d", ErrRecordTooLarge, len(rec.Payload), maxRecordBytes)
	}
	metaLen, err := checkedUint32(len(metaBytes))
	if err != nil {
		return 0, err
	}
	payloadLen, err := checkedUint32(len(rec.Payload))
	if err != nil {
		return 0, err
	}
	nanos := max(rec.ObservedAt.UTC().UnixNano(), 0)

	var hdr [frameHeaderSize]byte
	copy(hdr[0:4], frameMagic[:])
	binary.BigEndian.PutUint64(hdr[4:12], rec.Seq)
	binary.BigEndian.PutUint64(hdr[12:20], uint64(nanos))
	binary.BigEndian.PutUint32(hdr[20:24], metaLen)
	binary.BigEndian.PutUint32(hdr[24:28], payloadLen)

	hasher := crc32.New(crcTable)
	_, _ = hasher.Write(hdr[:])
	_, _ = hasher.Write(metaBytes)
	_, _ = hasher.Write(rec.Payload)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], hasher.Sum32())

	if err := writeAll(w, hdr[:], metaBytes, rec.Payload, crcBuf[:]); err != nil {
		return 0, err
	}
	return frameHeaderSize + len(metaBytes) + len(rec.Payload) + len(crcBuf), nil
}

type parsedFrameHeader struct {
	raw        [frameHeaderSize]byte
	seq        uint64
	nanos      uint64
	metaLen    uint32
	payloadLen uint32
}

func decodeNextFrame(r io.Reader, maxRecordBytes int) (EventRecord, error) {
	hdr, err := parseFrameHeader(r, maxRecordBytes)
	if err != nil {
		return EventRecord{}, err
	}

	body := make([]byte, int(hdr.metaLen)+int(hdr.payloadLen)+4)
	if _, err := io.ReadFull(r, body); err != nil {
		return EventRecord{}, fmt.Errorf("%w: truncated frame body: %w", ErrCorruptSegment, err)
	}
	metaBytes := body[:hdr.metaLen]
	payloadBytes := body[hdr.metaLen : hdr.metaLen+hdr.payloadLen]
	expectedCRC := binary.BigEndian.Uint32(body[hdr.metaLen+hdr.payloadLen:])

	if frameCRC(hdr.raw[:], metaBytes, payloadBytes) != expectedCRC {
		return EventRecord{}, fmt.Errorf("%w: crc32c mismatch at seq %d", ErrCorruptSegment, hdr.seq)
	}

	var meta frameMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return EventRecord{}, fmt.Errorf("%w: invalid frame metadata: %w", ErrCorruptSegment, err)
	}
	if hdr.nanos > math.MaxInt64 {
		return EventRecord{}, fmt.Errorf("%w: invalid timestamp", ErrCorruptSegment)
	}
	return EventRecord{
		Seq:        hdr.seq,
		ObservedAt: time.Unix(0, int64(hdr.nanos)).UTC(),
		Stream:     meta.Stream,
		Kind:       meta.Kind,
		Payload:    payloadBytes,
	}, nil
}

func parseFrameHeader(r io.Reader, maxRecordBytes int) (parsedFrameHeader, error) {
	var hdr parsedFrameHeader
	if _, err := io.ReadFull(r, hdr.raw[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return hdr, io.EOF
		}
		return hdr, fmt.Errorf("%w: read header: %w", ErrCorruptSegment, err)
	}
	if !bytes.Equal(hdr.raw[0:4], frameMagic[:]) {
		return hdr, fmt.Errorf("%w: invalid frame magic", ErrCorruptSegment)
	}
	hdr.seq = binary.BigEndian.Uint64(hdr.raw[4:12])
	hdr.nanos = binary.BigEndian.Uint64(hdr.raw[12:20])
	hdr.metaLen = binary.BigEndian.Uint32(hdr.raw[20:24])
	hdr.payloadLen = binary.BigEndian.Uint32(hdr.raw[24:28])
	if hdr.metaLen > DefaultMaxHeaderBytes || int(hdr.payloadLen) > maxRecordBytes || hdr.nanos > math.MaxInt64 {
		return hdr, fmt.Errorf("%w: frame header out of bounds", ErrCorruptSegment)
	}
	return hdr, nil
}

func frameCRC(hdr, metaBytes, payloadBytes []byte) uint32 {
	hasher := crc32.New(crcTable)
	_, _ = hasher.Write(hdr)
	_, _ = hasher.Write(metaBytes)
	_, _ = hasher.Write(payloadBytes)
	return hasher.Sum32()
}

func checkedUint32(value int) (uint32, error) {
	if value < 0 || uint64(value) > math.MaxUint32 {
		return 0, fmt.Errorf("%w: size %d overflows uint32", ErrRecordTooLarge, value)
	}
	return uint32(value), nil
}

func writeAll(w io.Writer, slices ...[]byte) error {
	for _, s := range slices {
		if len(s) == 0 {
			continue
		}
		if _, err := w.Write(s); err != nil {
			return err
		}
	}
	return nil
}
