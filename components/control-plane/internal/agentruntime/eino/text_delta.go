package eino

import (
	"context"
	"strings"
)

type textDeltaCallbackError struct{ err error }

func (failure textDeltaCallbackError) Error() string { return "text delta callback failed" }
func (failure textDeltaCallbackError) Unwrap() error { return failure.err }

// textDeltaEmitter keeps enough trailing bytes to detect a credential split
// across provider chunks. Only sanitized visible text reaches the caller.
type textDeltaEmitter struct {
	secret   string
	callback func(context.Context, string) error
	pending  string
}

func newTextDeltaEmitter(secret string, callback func(context.Context, string) error) *textDeltaEmitter {
	return &textDeltaEmitter{secret: secret, callback: callback}
}

func (emitter *textDeltaEmitter) Emit(ctx context.Context, delta string) error {
	if emitter == nil || emitter.callback == nil || delta == "" {
		return nil
	}
	emitter.pending += delta
	if emitter.secret != "" {
		emitter.pending = strings.ReplaceAll(emitter.pending, emitter.secret, "[REDACTED]")
	}
	retain := len(emitter.secret) - 1
	if retain < 0 {
		retain = 0
	}
	if len(emitter.pending) <= retain {
		return nil
	}
	cut := len(emitter.pending) - retain
	for cut > 0 && cut < len(emitter.pending) && emitter.pending[cut]&0xC0 == 0x80 {
		cut--
	}
	if cut == 0 {
		return nil
	}
	visible := emitter.pending[:cut]
	emitter.pending = emitter.pending[cut:]
	return emitter.send(ctx, visible)
}

func (emitter *textDeltaEmitter) Flush(ctx context.Context) error {
	if emitter == nil || emitter.callback == nil || emitter.pending == "" {
		return nil
	}
	visible := emitter.pending
	emitter.pending = ""
	return emitter.send(ctx, visible)
}

func (emitter *textDeltaEmitter) send(ctx context.Context, value string) error {
	if value == "" {
		return nil
	}
	if err := emitter.callback(ctx, value); err != nil {
		return textDeltaCallbackError{err: err}
	}
	return nil
}
