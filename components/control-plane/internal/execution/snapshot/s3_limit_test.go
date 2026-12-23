package runtimesnapshot

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadLimitedObjectEnforcesMaxBytes(t *testing.T) {
	got, err := readLimitedObject(bytes.NewReader([]byte("ok")), "k1", 4)
	if err != nil || string(got) != "ok" {
		t.Fatalf("readLimitedObject within limit = %q, %v", got, err)
	}
	if _, err := readLimitedObject(bytes.NewReader([]byte("12345")), "k2", 4); err == nil || !strings.Contains(err.Error(), "exceeds max size") {
		t.Fatalf("expected size limit error, got %v", err)
	}
}
