package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type fixtureNativeSession struct{ handler http.Handler }

func (f fixtureNativeSession) Run(ctx context.Context, owner string, generation uint64, input agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
	raw, _ := json.Marshal(input)
	req := httptest.NewRequest(http.MethodPost, agentbotv1.RunPath, bytes.NewReader(raw)).WithContext(ctx)
	req.Header.Set("X-Forwarded-User", owner)
	req.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(generation, 10))
	writer := &fixtureEventWriter{header: http.Header{}, emit: emit}
	f.handler.ServeHTTP(writer, req)
	if writer.status >= 400 {
		return errors.New("fixture native failure")
	}
	if writer.err != nil {
		return writer.err
	}

	return nil
}
func newTestMemberEngine(legacy *supervisorManagedEngine, session any, generation uint64) *MemberExecutionEngine {
	if typed, ok := session.(NativeSession); ok {
		return NewMemberExecutionEngine(legacy, typed, generation)
	}
	return NewMemberExecutionEngine(legacy, fixtureNativeSession{session.(http.Handler)}, generation)
}
func projectValue(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func consumeMemberJSON(w *memberEventSink, raw []byte) error {
	var event agentbotv1.Event
	if err := json.Unmarshal(raw, &event); err != nil {
		return err
	}
	return w.consume(event)
}

type fixtureEventWriter struct {
	header http.Header
	status int
	emit   func(agentbotv1.Event) error
	err    error
}

func (w *fixtureEventWriter) Header() http.Header    { return w.header }
func (w *fixtureEventWriter) WriteHeader(status int) { w.status = status }
func (w *fixtureEventWriter) Flush()                 {}
func (w *fixtureEventWriter) Write(raw []byte) (int, error) {
	if w.status >= 400 {
		return len(raw), nil
	}
	var event agentbotv1.Event
	if err := json.Unmarshal(bytes.TrimSpace(raw), &event); err != nil {
		w.err = err
		return 0, err
	}
	w.err = w.emit(event)
	return len(raw), w.err
}
