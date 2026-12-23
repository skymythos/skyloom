package connectorbroker

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	} `json:"params"`
}

func (b *Broker) Handler() http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet && request.URL.Path == "/internal/enterprise-docs/healthz" {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte("{\"status\":\"ok\"}\n"))
			return
		}
		if request.Method != http.MethodPost {
			http.Error(writer, "POST required", http.StatusMethodNotAllowed)
			return
		}
		token := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer "))
		if token == "" || token == request.Header.Get("Authorization") {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		var call rpcRequest
		decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 1<<20))
		if decoder.Decode(&call) != nil || call.JSONRPC != "2.0" {
			writeRPCError(writer, call.ID, -32600, "invalid request")
			return
		}
		switch call.Method {
		case "initialize":
			if _, err := b.List(request.Context(), token); err != nil {
				writeBrokerError(writer, call.ID, err)
				return
			}
			writeRPCResult(writer, call.ID, map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "enterprise-docs", "version": "1.0.0"}})
		case "notifications/initialized":
			if _, err := b.List(request.Context(), token); err != nil {
				writeBrokerError(writer, call.ID, err)
				return
			}
			writer.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if _, err := b.List(request.Context(), token); err != nil {
				writeBrokerError(writer, call.ID, err)
				return
			}
			writeRPCResult(writer, call.ID, map[string]any{"tools": []any{
				map[string]any{"name": "requirement_list", "description": "List the enterprise requirement sources allowlisted for this task.", "inputSchema": map[string]any{"type": "object", "additionalProperties": false}},
				map[string]any{"name": "requirement_read", "description": "Read one task-allowlisted enterprise requirement document and freeze its first observed revision.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"sourceId": map[string]any{"type": "string"}}, "required": []string{"sourceId"}, "additionalProperties": false}},
			}})
		case "tools/call":
			if call.Params.Name == "requirement_list" {
				sources, err := b.List(request.Context(), token)
				if err != nil {
					writeBrokerError(writer, call.ID, err)
					return
				}
				content, _ := json.Marshal(sources)
				writeRPCResult(writer, call.ID, map[string]any{"content": []any{map[string]any{"type": "text", "text": string(content)}}, "structuredContent": map[string]any{"sources": sources}})
				return
			}
			if call.Params.Name != "requirement_read" {
				writeRPCError(writer, call.ID, -32601, "tool not found")
				return
			}
			sourceID, _ := call.Params.Arguments["sourceId"].(string)
			snapshot, err := b.Read(request.Context(), token, sourceID)
			if err != nil {
				writeBrokerError(writer, call.ID, err)
				return
			}
			content, _ := json.Marshal(map[string]any{"sourceId": snapshot.SourceID, "provider": snapshot.Provider, "title": snapshot.Title, "canonicalUrl": snapshot.CanonicalURL, "externalRevision": snapshot.ExternalRevision, "sha256": snapshot.SHA256, "frozenAt": snapshot.FrozenAt, "markdown": snapshot.Markdown})
			writeRPCResult(writer, call.ID, map[string]any{"content": []any{map[string]any{"type": "text", "text": string(content)}}, "structuredContent": map[string]any{"sourceId": snapshot.SourceID, "title": snapshot.Title, "sha256": snapshot.SHA256}})
		default:
			writeRPCError(writer, call.ID, -32601, "method not found")
		}
	})
}

func writeBrokerError(writer http.ResponseWriter, id json.RawMessage, err error) {
	if errors.Is(err, ErrUnauthorized) {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	if errors.Is(err, ErrForbidden) {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	writeRPCError(writer, id, -32000, "connector read failed")
}

func writeRPCResult(writer http.ResponseWriter, id json.RawMessage, result any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func writeRPCError(writer http.ResponseWriter, id json.RawMessage, code int, message string) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}
