package agentbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

func FuzzStreamHandshakeAndFrameDecode(f *testing.F) {
	f.Add([]byte(`{"version":1,"role":"owner","sessionId":"s1","arguments":["--print"],"cwd":"/workspace"}` + "\n" + `{"stream":"stdout","data":"aGVsbG8="}` + "\n"))
	f.Add([]byte(`{"version":1,"role":"observer"}` + "\n" + `{"stream":"exit","exitCode":0}` + "\n"))
	f.Add([]byte("{corrupt\n"))

	f.Fuzz(func(t *testing.T, payload []byte) {
		if len(payload) > 64<<10 {
			payload = payload[:64<<10]
		}
		scanner := safeio.NewLineScanner(bytes.NewReader(payload), 64<<10)
		for scanner.Scan() {
			line := scanner.Bytes()
			var hs StreamHandshake
			_ = json.Unmarshal(line, &hs)
			var frame StreamFrame
			if err := json.Unmarshal(line, &frame); err != nil {
				continue
			}
			encoded, encErr := json.Marshal(frame)
			if encErr != nil {
				t.Fatalf("re-marshal frame failed: %v", encErr)
			}
			var roundtrip StreamFrame
			if err := json.Unmarshal(encoded, &roundtrip); err != nil {
				t.Fatalf("roundtrip unmarshal failed: %v", err)
			}
		}

		if err := BridgeNDJSONWebSocket(context.Background(), "relative.sock", bytes.NewReader(payload), &bytes.Buffer{}); err == nil {
			t.Fatal("expected relative socket path to be rejected")
		}
	})
}
