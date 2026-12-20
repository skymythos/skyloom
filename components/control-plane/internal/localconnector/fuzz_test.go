package localconnector

import (
	"encoding/json"
	"strings"
	"testing"
)

func FuzzExternalBrowserURLAndRPCFrameDecode(f *testing.F) {
	f.Add("https://example.com/docs", "write", `{"type":"res","id":"1","result":{"ok":true}}`)
	f.Add("javascript:alert(1)", "delete", `{"type":"res","id":"2","error":{"code":"offline","message":"down"}}`)
	f.Add("file:///etc/passwd", "chmod", `{"broken":`)
	f.Add("http://127.0.0.1:8080/a\nb", "rename", `{}`)

	f.Fuzz(func(t *testing.T, rawURL, action, frameJSON string) {
		if validExternalBrowserURL(rawURL) {
			trimmed := strings.TrimSpace(rawURL)
			if strings.ContainsAny(trimmed, "\r\n\x00") {
				t.Fatalf("validExternalBrowserURL accepted control chars: %q", rawURL)
			}
		}
		lower := strings.ToLower(strings.TrimSpace(rawURL))
		if (strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "file:") || strings.HasPrefix(lower, "data:")) && validExternalBrowserURL(rawURL) {
			t.Fatalf("validExternalBrowserURL accepted unsafe scheme: %q", rawURL)
		}

		_ = validMutateAction(action)

		var frame Frame
		if err := json.Unmarshal([]byte(frameJSON), &frame); err == nil {
			_, _ = decodeRPCResponse(frame)
		}
		_, _ = marshalOptionalParams(frame.Params)
	})
}
