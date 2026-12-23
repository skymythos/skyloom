package projectide

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
)

func TestEmbeddedOriginReadsConsoleAddress(t *testing.T) {
	base := "https://old.example"
	var resolveErr error
	s := &Service{config: Config{ResolveConsoleOrigin: func(context.Context) (string, error) { return base, resolveErr }}}
	r := httptest.NewRequest("POST", "https://old.example/", nil)
	r.Header.Set("Origin", base)
	if !s.embeddedOrigin(r, true) {
		t.Fatal("old origin rejected")
	}
	base = "https://new.example"
	if s.embeddedOrigin(r, true) {
		t.Fatal("old origin accepted after change")
	}
	r.Header.Set("Origin", base)
	if !s.embeddedOrigin(r, true) {
		t.Fatal("new origin rejected")
	}
	resolveErr = errors.New("database unavailable")
	if s.embeddedOrigin(r, true) || s.requestOrigin(r) != nil {
		t.Fatal("database failure accepted")
	}
	resolveErr = nil
	base = ""
	if s.embeddedOrigin(r, false) || s.requestOrigin(r) != nil {
		t.Fatal("empty address accepted")
	}
}
