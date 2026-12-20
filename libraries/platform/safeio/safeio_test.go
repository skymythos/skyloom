package safeio

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

type errReader struct {
	prefix string
	err    error
}

func (e *errReader) Read(p []byte) (int, error) {
	if e.prefix != "" {
		n := copy(p, e.prefix)
		e.prefix = ""
		return n, e.err
	}
	return 0, e.err
}

func TestReadAllLimitBoundaries(t *testing.T) {
	t.Parallel()

	got, err := ReadAllLimit(strings.NewReader("abc"), 4)
	if err != nil || string(got) != "abc" {
		t.Fatalf("below limit: got=%q err=%v", got, err)
	}

	got, err = ReadAllLimit(strings.NewReader("abcd"), 4)
	if err != nil || string(got) != "abcd" {
		t.Fatalf("at exact limit: got=%q err=%v", got, err)
	}

	got, err = ReadAllLimit(strings.NewReader("abcde"), 4)
	if !errors.Is(err, ErrLimitExceeded) || got != nil {
		t.Fatalf("above limit: got=%v err=%v, want ErrLimitExceeded", got, err)
	}

	if _, err := ReadAllLimit(nil, 4); err == nil {
		t.Fatal("expected error for nil reader")
	}
	if _, err := ReadAllLimit(strings.NewReader("a"), 0); err == nil {
		t.Fatal("expected error for non-positive limit")
	}

	sentinel := errors.New("boom")
	if _, err := ReadAllLimit(&errReader{err: sentinel}, 16); !errors.Is(err, sentinel) {
		t.Fatalf("expected underlying error propagation, got %v", err)
	}
}

func TestReadPrefixTruncatesSafely(t *testing.T) {
	t.Parallel()

	got, err := ReadPrefix(strings.NewReader("hello world"), 5)
	if err != nil {
		t.Fatalf("ReadPrefix err = %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("ReadPrefix = %q, want hello", got)
	}
}

func TestNewLineScannerHandlesLinesAboveDefault64KB(t *testing.T) {
	t.Parallel()

	longLine := strings.Repeat("x", 128<<10)
	scanner := NewLineScanner(strings.NewReader(longLine+"\n"), 256<<10)
	if !scanner.Scan() {
		t.Fatalf("expected scan success, err=%v", scanner.Err())
	}
	if len(scanner.Bytes()) != len(longLine) {
		t.Fatalf("line length = %d, want %d", len(scanner.Bytes()), len(longLine))
	}

	tooLong := strings.Repeat("y", 300<<10)
	scanner = NewLineScanner(strings.NewReader(tooLong+"\n"), 256<<10)
	if scanner.Scan() || !errors.Is(scanner.Err(), bufio.ErrTooLong) {
		t.Fatalf("expected ErrTooLong above maxLineBytes, got scan=%v err=%v", scanner.Scan(), scanner.Err())
	}
}

func TestReadLineLimit(t *testing.T) {
	t.Parallel()

	payload := bytes.Repeat([]byte("a"), 120)
	br := bufio.NewReaderSize(bytes.NewReader(append(payload, '\n')), 16)
	line, err := ReadLineLimit(br, 256)
	if err != nil {
		t.Fatalf("ReadLineLimit err = %v", err)
	}
	if len(line) != 121 {
		t.Fatalf("len(line) = %d, want 121", len(line))
	}

	_, err = ReadLineLimit(br, 256)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF, got %v", err)
	}

	over := bufio.NewReaderSize(strings.NewReader("1234567890\n"), 4)
	if _, err := ReadLineLimit(over, 8); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("expected ErrLimitExceeded, got %v", err)
	}
}

func BenchmarkReadAllLimit(b *testing.B) {
	payload := strings.Repeat("a", 32<<10)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ReadAllLimit(strings.NewReader(payload), 64<<10); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNewLineScanner(b *testing.B) {
	line := strings.Repeat("x", 1024) + "\n"
	doc := strings.Repeat(line, 64)
	b.ReportAllocs()
	for b.Loop() {
		scanner := NewLineScanner(strings.NewReader(doc), 256<<10)
		for scanner.Scan() {
		}
		if err := scanner.Err(); err != nil {
			b.Fatal(err)
		}
	}
}
