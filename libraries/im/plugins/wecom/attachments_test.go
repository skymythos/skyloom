package wecom

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

func encryptWeComMedia(t *testing.T, plain, key []byte) []byte {
	t.Helper()
	pad := 32 - (len(plain) % 32)
	if pad == 0 {
		pad = 32
	}
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, key[:aes.BlockSize]).CryptBlocks(out, padded)
	return out
}

func TestWeComAESDecryptAndInboundMediaSanitization(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	aesKey := base64.RawStdEncoding.EncodeToString(key)
	plaintext := []byte("hello decrypted wecom file content!")
	ciphertext := encryptWeComMedia(t, plaintext, key)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(ciphertext)
	}))
	defer srv.Close()

	a, err := New(testConfig(make(chan imgateway.InboundEvent, 1), &testStore{}))
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()
	var got imgateway.InboundEvent
	a.cfg.HandleInbound = func(_ context.Context, ev imgateway.InboundEvent) error { got = ev; return nil }

	body, _ := json.Marshal(map[string]any{
		"msgid":    "m-file-1",
		"aibotid":  "bot",
		"chattype": "single",
		"from":     map[string]string{"userid": "alice"},
		"msgtype":  "file",
		"file":     map[string]string{"url": srv.URL + "/enc", "aeskey": aesKey, "filename": "spec.txt"},
	})
	if err := a.handleMessage(t.Context(), frame{Body: body}); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Kind != "file" || got.Attachments[0].Name != "spec.txt" {
		t.Fatalf("attachments=%+v", got.Attachments)
	}
	if strings.Contains(string(got.Payload), aesKey) || strings.Contains(string(got.Payload), srv.URL) {
		t.Fatal("aeskey or temp url leaked into payload")
	}
	decrypted, err := downloadMessageResource(t.Context(), srv.Client(), "bot", got.Attachments[0])
	if err != nil || string(decrypted) != string(plaintext) {
		t.Fatalf("decrypted=%q err=%v", decrypted, err)
	}
}

func TestWeComSendBotMediaChunkedUpload(t *testing.T) {
	s := newTestServer(t)
	store := &testStore{}
	cfg := testConfig(make(chan imgateway.InboundEvent, 1), store)
	a, conn, _ := startTestAdapter(t, s, cfg)

	data := bytes.Repeat([]byte("A"), uploadChunkBytes+100)
	done := make(chan error, 1)
	go func() {
		done <- a.SendBotMedia(t.Context(), replyFor(cfg), imgateway.OutboundMedia{Name: "big.bin", Data: data})
	}()

	fInit := s.next(t)
	if fInit.Command != "aibot_upload_media_init" {
		t.Fatalf("expected init, got %s", fInit.Command)
	}
	ackBody(t, conn, fInit, `{"upload_id":"up-1"}`)

	fChunk0 := s.next(t)
	if fChunk0.Command != "aibot_upload_media_chunk" || !strings.Contains(string(fChunk0.Body), `"chunk_index":0`) {
		t.Fatalf("expected chunk 0, got %s %s", fChunk0.Command, fChunk0.Body)
	}
	ackBody(t, conn, fChunk0, `{}`)

	fChunk1 := s.next(t)
	if fChunk1.Command != "aibot_upload_media_chunk" || !strings.Contains(string(fChunk1.Body), `"chunk_index":1`) {
		t.Fatalf("expected chunk 1, got %s %s", fChunk1.Command, fChunk1.Body)
	}
	ackBody(t, conn, fChunk1, `{}`)

	fFinish := s.next(t)
	if fFinish.Command != "aibot_upload_media_finish" {
		t.Fatalf("expected finish, got %s", fFinish.Command)
	}
	ackBody(t, conn, fFinish, `{"media_id":"media-999"}`)

	fSend := s.next(t)
	if fSend.Command != "aibot_send_msg" || !strings.Contains(string(fSend.Body), `"media-999"`) {
		t.Fatalf("expected send_msg with media_id, got %s %s", fSend.Command, fSend.Body)
	}
	ack(t, conn, fSend, 0)

	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func ackBody(t *testing.T, conn *websocket.Conn, f serverFrame, rawBody string) {
	t.Helper()
	msg := map[string]any{
		"headers": map[string]string{"req_id": f.Headers.RequestID},
		"errcode": 0,
		"body":    json.RawMessage(rawBody),
	}
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatal(err)
	}
}
