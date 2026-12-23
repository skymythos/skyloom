package agentconversation

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
)

// sessionToolRequestID 绑定本轮、可信服务名和 JSON-RPC ID，屏蔽客户端伪造的内部头。
func sessionToolRequestID(turn, serverName string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("X-Fusion-MCP-Request-ID")
		if r.Method == http.MethodPost && r.Body != nil {
			body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20+1))
			_ = r.Body.Close()
			if err != nil {
				http.Error(w, "invalid MCP request", http.StatusBadRequest)
				return
			}
			if len(body) > 2<<20 {
				http.Error(w, "MCP request is too large", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			var envelope struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(body, &envelope) == nil && len(envelope.ID) > 0 && string(envelope.ID) != "null" {
				digest := sha256.Sum256(append([]byte(turn+"\x00"+serverName+"\x00"), envelope.ID...))
				r.Header.Set("X-Fusion-MCP-Request-ID", "mcp-call-"+base64.RawURLEncoding.EncodeToString(digest[:]))
			}
		}
		next.ServeHTTP(w, r)
	})
}
