package safeio

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"
)

func FuzzReadAllLimit(f *testing.F) {
	f.Add([]byte(""), int64(0))
	f.Add([]byte("hello world"), int64(5))
	f.Add([]byte("hello world"), int64(11))
	f.Add([]byte("hello world"), int64(64))
	f.Add([]byte("line1\nline2\n"), int64(-1))

	f.Fuzz(func(t *testing.T, data []byte, limit int64) {
		if limit > 1<<20 {
			limit = 1 << 20
		}
		out, err := ReadAllLimit(bytes.NewReader(data), limit)
		if limit <= 0 {
			if err == nil {
				t.Fatalf("expected error for non-positive limit %d", limit)
			}
			return
		}
		if int64(len(data)) > limit {
			if !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("data len %d > limit %d: got err=%v", len(data), limit, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("unexpected error for len %d <= limit %d: %v", len(data), limit, err)
		}
		if !bytes.Equal(out, data) {
			t.Fatalf("output mismatch: got %d bytes, want %d", len(out), len(data))
		}
	})
}

func FuzzReadLineLimit(f *testing.F) {
	f.Add([]byte("alpha\nbeta\n"), 16)
	f.Add([]byte("unterminated-line"), 8)
	f.Add([]byte("unterminated-line"), 64)
	f.Add([]byte("\n\n"), 1)

	f.Fuzz(func(t *testing.T, data []byte, limit int) {
		if limit > 64<<10 {
			limit = 64 << 10
		}
		effective := limit
		if effective <= 0 {
			effective = DefaultMaxLineBytes
		}
		br := bufio.NewReaderSize(bytes.NewReader(data), 16)
		for {
			line, err := ReadLineLimit(br, limit)
			if err == nil {
				if len(line) > effective {
					t.Fatalf("line len %d > effective limit %d", len(line), effective)
				}
				continue
			}
			if errors.Is(err, io.EOF) || errors.Is(err, ErrLimitExceeded) {
				break
			}
			t.Fatalf("unexpected ReadLineLimit error: %v", err)
		}

		scanner := NewLineScanner(bytes.NewReader(data), limit)
		for scanner.Scan() {
			if len(scanner.Bytes()) > effective {
				t.Fatalf("scanner token %d > effective limit %d", len(scanner.Bytes()), effective)
			}
		}
		if err := scanner.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
			t.Fatalf("unexpected scanner error: %v", err)
		}
	})
}
