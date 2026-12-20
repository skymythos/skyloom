package skybotplan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// PrepareAgentSubscriptionResponses normalizes an OpenAI Responses request for
// ChatGPT plan tokens while preserving tool definitions and tool-call history.
func PrepareAgentSubscriptionResponses(r io.Reader) ([]byte, error) {
	var payload map[string]json.RawMessage
	decoder := json.NewDecoder(r)
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("runtime produced invalid inference JSON")
	}
	var sentModel string
	if err := json.Unmarshal(payload["model"], &sentModel); err != nil || strings.TrimSpace(sentModel) == "" {
		return nil, errors.New("runtime requested an invalid model")
	}
	req := map[string]json.RawMessage{
		"model": payload["model"], "store": json.RawMessage("false"), "stream": json.RawMessage("true"),
	}
	for _, key := range []string{
		"instructions", "reasoning", "text", "include", "tools", "tool_choice",
		"parallel_tool_calls", "max_output_tokens", "temperature", "top_p", "truncation",
	} {
		if value, exists := payload[key]; exists {
			req[key] = value
		}
	}
	input, err := agentSubscriptionInput(payload["input"])
	if err != nil {
		return nil, err
	}
	req["input"] = input
	return json.Marshal(req)
}

func normalizeSubscriptionInputItem(item map[string]json.RawMessage) (map[string]json.RawMessage, bool) {
	var kind string
	_ = json.Unmarshal(item["type"], &kind)
	if kind == "additional_tools" {
		return nil, false
	}
	if kind == "" || kind == "message" {
		var role string
		_ = json.Unmarshal(item["role"], &role)
		if role == "system" {
			item["role"] = json.RawMessage(`"developer"`)
		}
	}
	return item, true
}

func agentSubscriptionInput(raw json.RawMessage) (json.RawMessage, error) {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		return raw, nil
	}
	var input []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &input); err != nil || len(input) == 0 {
		return nil, errors.New("subscription requires a non-empty Responses input")
	}
	items := input[:0]
	for _, item := range input {
		if normalized, keep := normalizeSubscriptionInputItem(item); keep {
			items = append(items, normalized)
		}
	}
	if len(items) == 0 {
		return nil, errors.New("subscription requires at least one input item")
	}
	return json.Marshal(items)
}

// ForwardSubscriptionResponses proxies a Responses API request using the
// owner's ChatGPT plan token and streams the upstream response back to r.
func ForwardSubscriptionResponses(ctx context.Context, w http.ResponseWriter, body []byte, client *http.Client, baseOrigin, accessToken string) {
	origin := strings.TrimRight(baseOrigin, "/")
	if origin == "" {
		origin = planResource
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/responses", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "invalid upstream route", http.StatusBadGateway)
		return
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Originator", applicationName)
	req.Header.Set("User-Agent", applicationName+"/0.1.0")
	res, err := client.Do(req)
	if err != nil {
		http.Error(w, "provider request failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = res.Body.Close() }()
	if contentType := res.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(res.StatusCode)
	copyFlushedStream(w, res.Body)
}

func copyFlushedStream(w http.ResponseWriter, body io.Reader) {
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			_ = rc.Flush()
		}
		if err != nil {
			return
		}
	}
}
