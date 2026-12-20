package botchannel

import (
	"context"
	"errors"
	"testing"
)

func TestLoginHintReadsCurrentConsoleAddress(t *testing.T) {
	base := "https://old.example"
	var readErr error
	engine := &Engine{resolveLoginURL: func(context.Context) (string, error) { return base, readErr }}
	for _, address := range []string{"https://old.example", "https://new.example"} {
		base = address
		hint, err := engine.loginHint(t.Context())
		if err != nil || hint != "\n"+address {
			t.Fatalf("hint=%q err=%v", hint, err)
		}
	}
	readErr = errors.New("database unavailable")
	if _, err := engine.loginHint(t.Context()); !errors.Is(err, readErr) {
		t.Fatalf("error=%v", err)
	}
}
