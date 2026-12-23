package autopilothttp

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/sse"
)

const compatPrefix = "/api/autopilot/compat/"

// CompatHandler 提供 OpenAI Agents API 与 Claude Managed Agents 双协议兼容接入入口。
type CompatHandler struct {
	Service *autopilot.Service
}

type openAICreateSessionBody struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	AgentID     string `json:"agent_id"`
	Input       string `json:"input,omitempty"`
}

type openAISendTurnBody struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Input       string `json:"input"`
	Stream      bool   `json:"stream,omitempty"`
}

type claudeCreateSessionBody struct {
	WorkspaceID    string `json:"workspaceId,omitempty"`
	Agent          string `json:"agent"`
	EnvironmentID  string `json:"environment_id,omitempty"` // 安全边界：兼容层明确忽略，防止越权覆盖绑定环境
	InitialMessage string `json:"initial_message,omitempty"`
}

type claudeContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type claudeEventInput struct {
	Type    string               `json:"type"`
	Content []claudeContentBlock `json:"content,omitempty"`
	Reason  string               `json:"reason,omitempty"`
}

type claudePostEventsBody struct {
	WorkspaceID string             `json:"workspaceId,omitempty"`
	Events      []claudeEventInput `json:"events"`
}

func (h CompatHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Service == nil {
		fail(w, r, autopilot.ErrUnavailable)
		return
	}
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, compatPrefix), "/")
	parts := strings.Split(trimmed, "/")
	switch {
	case len(parts) >= 4 && parts[0] == "openai" && parts[1] == "v1":
		h.serveOpenAI(w, r, parts[2:])
	case len(parts) >= 3 && parts[0] == "anthropic" && parts[1] == "v1":
		h.serveAnthropic(w, r, parts[2:])
	default:
		http.NotFound(w, r)
	}
}

func (h CompatHandler) serveOpenAI(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) < 2 || parts[0] != "agents" || parts[1] != "sessions" {
		http.NotFound(w, r)
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		h.openAICreateSession(w, r)
		return
	}
	if len(parts) == 3 && r.Method == http.MethodPost {
		h.openAISendTurn(w, r, parts[2])
		return
	}
	if len(parts) == 3 && r.Method == http.MethodGet {
		h.openAIGetSession(w, r, parts[2])
		return
	}
	http.NotFound(w, r)
}

func (h CompatHandler) serveAnthropic(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) == 0 || parts[0] != "sessions" {
		http.NotFound(w, r)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodPost {
		h.claudeCreateSession(w, r)
		return
	}
	if len(parts) == 2 && r.Method == http.MethodGet {
		h.claudeGetSession(w, r, parts[1])
		return
	}
	h.serveAnthropicSessionEvents(w, r, parts)
}

func (h CompatHandler) serveAnthropicSessionEvents(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) < 3 || parts[2] != "events" {
		http.NotFound(w, r)
		return
	}
	if len(parts) == 3 && r.Method == http.MethodPost {
		h.claudePostEvents(w, r, parts[1])
		return
	}
	if len(parts) == 4 && parts[3] == "stream" && r.Method == http.MethodGet {
		h.claudeStreamEvents(w, r, parts[1])
		return
	}
	http.NotFound(w, r)
}

func (h CompatHandler) openAICreateSession(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSONCompat[openAICreateSessionBody](w, r)
	if !ok {
		return
	}
	sess, err := h.createCompatSession(r, body.WorkspaceID, body.AgentID, "openai_agents", body.Input)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusCreated, formatOpenAISession(sess))
}

func (h CompatHandler) openAISendTurn(w http.ResponseWriter, r *http.Request, sessionID string) {
	body, ok := decodeJSONCompat[openAISendTurnBody](w, r)
	if !ok {
		return
	}
	ws, actorID, allowed := resolveSessionCaller(r.Context(), body.WorkspaceID, true, openapikey.ScopeAutopilotSessionsInvoke)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	if err := h.verifySessionInvoke(r, ws, sessionID); err != nil {
		fail(w, r, err)
		return
	}
	sess, err := h.Service.PostSessionEvent(r.Context(), ws, sessionID, actorID, autopilot.PostEventInput{
		Type: "user.message",
		Text: body.Input,
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	if body.Stream {
		h.streamCompatSSE(w, r, ws, sessionID, "openai")
		return
	}
	writeJSONStatus(w, http.StatusOK, formatOpenAISession(sess))
}

func (h CompatHandler) openAIGetSession(w http.ResponseWriter, r *http.Request, sessionID string) {
	ws, _, allowed := resolveSessionCaller(r.Context(), r.URL.Query().Get("workspaceId"), false, openapikey.ScopeAutopilotSessionsRead)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	sess, _, err := h.Service.GetSession(r.Context(), ws, sessionID)
	if err != nil {
		fail(w, r, err)
		return
	}
	if !allowsMachineAgentRead(r.Context(), sess.AgentID, sess.AgentSlug) {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	writeJSONStatus(w, http.StatusOK, formatOpenAISession(sess))
}

func (h CompatHandler) claudeCreateSession(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSONCompat[claudeCreateSessionBody](w, r)
	if !ok {
		return
	}
	// 故意忽略 body.EnvironmentID：运行环境固定使用 Managed Agent 已绑定环境。
	_ = body.EnvironmentID
	sess, err := h.createCompatSession(r, body.WorkspaceID, body.Agent, "claude_managed", body.InitialMessage)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusCreated, formatClaudeSession(sess, nil))
}

func (h CompatHandler) claudeGetSession(w http.ResponseWriter, r *http.Request, sessionID string) {
	ws, _, allowed := resolveSessionCaller(r.Context(), r.URL.Query().Get("workspaceId"), false, openapikey.ScopeAutopilotSessionsRead)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	sess, events, err := h.Service.GetSession(r.Context(), ws, sessionID)
	if err != nil {
		fail(w, r, err)
		return
	}
	if !allowsMachineAgentRead(r.Context(), sess.AgentID, sess.AgentSlug) {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	writeJSONStatus(w, http.StatusOK, formatClaudeSession(sess, events))
}

func (h CompatHandler) claudePostEvents(w http.ResponseWriter, r *http.Request, sessionID string) {
	body, ok := decodeJSONCompat[claudePostEventsBody](w, r)
	if !ok {
		return
	}
	ws, actorID, allowed := resolveSessionCaller(r.Context(), body.WorkspaceID, true, openapikey.ScopeAutopilotSessionsInvoke)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	if err := h.verifySessionInvoke(r, ws, sessionID); err != nil {
		fail(w, r, err)
		return
	}
	if len(body.Events) == 0 {
		fail(w, r, autopilot.ErrInvalid)
		return
	}
	sess, err := h.applyClaudeEvents(r, ws, sessionID, actorID, body.Events)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, formatClaudeSession(sess, nil))
}

func (h CompatHandler) applyClaudeEvents(r *http.Request, ws, sessionID, actorID string, events []claudeEventInput) (autopilot.Session, error) {
	var latest autopilot.Session
	for _, ev := range events {
		input, err := translateClaudeEvent(ev)
		if err != nil {
			return autopilot.Session{}, err
		}
		sess, err := h.Service.PostSessionEvent(r.Context(), ws, sessionID, actorID, input)
		if err != nil {
			return autopilot.Session{}, err
		}
		latest = sess
	}
	return latest, nil
}

func (h CompatHandler) claudeStreamEvents(w http.ResponseWriter, r *http.Request, sessionID string) {
	ws, _, allowed := resolveSessionCaller(r.Context(), r.URL.Query().Get("workspaceId"), false, openapikey.ScopeAutopilotSessionsRead)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	sess, _, err := h.Service.GetSession(r.Context(), ws, sessionID)
	if err != nil {
		fail(w, r, err)
		return
	}
	if !allowsMachineAgentRead(r.Context(), sess.AgentID, sess.AgentSlug) {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	h.streamCompatSSE(w, r, ws, sessionID, "claude")
}

func (h CompatHandler) createCompatSession(r *http.Request, requestedWS, agentRef, channel, initialMsg string) (autopilot.Session, error) {
	ws, actorID, allowed := resolveSessionCaller(r.Context(), requestedWS, true, openapikey.ScopeAutopilotSessionsInvoke)
	if !allowed {
		return autopilot.Session{}, autopilot.ErrForbidden
	}
	agent, err := resolveAuthorizedAgentForInvoke(r.Context(), h.Service, ws, agentRef)
	if err != nil {
		return autopilot.Session{}, err
	}
	return h.Service.CreateSession(r.Context(), ws, agent.ID, actorID, autopilot.CreateSessionInput{
		Channel:        channel,
		InitialMessage: initialMsg,
	})
}

func (h CompatHandler) verifySessionInvoke(r *http.Request, ws, sessionID string) error {
	existing, _, err := h.Service.GetSession(r.Context(), ws, sessionID)
	if err != nil {
		return err
	}
	if !allowsMachineAgentInvoke(r.Context(), autopilot.ManagedAgent{ID: existing.AgentID, Slug: existing.AgentSlug}) {
		return autopilot.ErrForbidden
	}
	return nil
}

func (h CompatHandler) streamCompatSSE(w http.ResponseWriter, r *http.Request, ws, sessionID, proto string) {
	afterSeq, err := sse.ParseLastEventID(r)
	if err != nil {
		fail(w, r, autopilot.ErrInvalid)
		return
	}
	sub, err := h.Service.SubscribeSession(r.Context(), ws, sessionID, afterSeq)
	if err != nil {
		fail(w, r, err)
		return
	}
	defer sub.Cancel()

	sw := sse.Begin(w)
	if err := sw.Event(sse.Event{ID: "0", Type: compatSnapshotEvent(proto), Data: sub.Snapshot}); err != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub.Events:
			if !ok {
				return
			}
			evType, payload := translateCompatStreamEvent(proto, ev)
			_ = sw.Event(sse.Event{ID: strconv.FormatUint(ev.Seq, 10), Type: evType, Data: payload})
			if ev.Kind == "run.terminal" {
				return
			}
		}
	}
}

func compatSnapshotEvent(proto string) string {
	if proto == "claude" {
		return "session.status_running"
	}
	return "session.snapshot"
}

type compatStreamIdlePayload struct {
	Type  string            `json:"type"`
	Event managed.LiveEvent `json:"event"`
}

type openAISessionDTO struct {
	ID        string `json:"id"`
	Object    string `json:"object"`
	AgentID   string `json:"agent_id"`
	Status    string `json:"status"`
	TurnCount int    `json:"turn_count"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type claudeSessionDTO struct {
	ID        string                    `json:"id"`
	Type      string                    `json:"type"`
	Agent     string                    `json:"agent"`
	Status    string                    `json:"status"`
	TurnCount int                       `json:"turn_count"`
	CreatedAt string                    `json:"created_at"`
	UpdatedAt string                    `json:"updated_at"`
	Events    *[]autopilot.SessionEvent `json:"events,omitempty"`
}

func translateCompatStreamEvent(proto string, ev managed.LiveEvent) (string, any) {
	if proto == "claude" && ev.Kind == "run.terminal" {
		return "session.status_idle", compatStreamIdlePayload{Type: "session.status_idle", Event: ev}
	}
	return ev.Kind, ev
}

func translateClaudeEvent(ev claudeEventInput) (autopilot.PostEventInput, error) {
	switch ev.Type {
	case "user.message":
		return autopilot.PostEventInput{Type: "user.message", Text: joinClaudeText(ev.Content)}, nil
	case "session.terminate":
		return autopilot.PostEventInput{Type: "session.terminate", Reason: ev.Reason}, nil
	default:
		return autopilot.PostEventInput{}, autopilot.ErrInvalid
	}
}

func joinClaudeText(blocks []claudeContentBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func formatOpenAISession(sess autopilot.Session) openAISessionDTO {
	return openAISessionDTO{
		ID:        sess.ID,
		Object:    "agent.session",
		AgentID:   sess.AgentID,
		Status:    sess.Status,
		TurnCount: sess.TurnCount,
		CreatedAt: sess.CreatedAt.Unix(),
		UpdatedAt: sess.UpdatedAt.Unix(),
	}
}

func formatClaudeSession(sess autopilot.Session, events []autopilot.SessionEvent) claudeSessionDTO {
	out := claudeSessionDTO{
		ID:        sess.ID,
		Type:      "session",
		Agent:     sess.AgentID,
		Status:    sess.Status,
		TurnCount: sess.TurnCount,
		CreatedAt: sess.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: sess.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if events != nil {
		copied := events
		out.Events = &copied
	}
	return out
}

func decodeJSONCompat[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var out T
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if dec.Decode(&out) != nil {
		fail(w, r, autopilot.ErrInvalid)
		return out, false
	}
	return out, true
}

func writeJSONStatus(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
