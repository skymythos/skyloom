package autopilothttp

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/sse"
)

type sessionDetailResponse struct {
	Session autopilot.Session        `json:"session"`
	Events  []autopilot.SessionEvent `json:"events"`
}

type createSessionBody struct {
	WorkspaceID string `json:"workspaceId"`
	autopilot.CreateSessionInput
}

type postEventBody struct {
	WorkspaceID string `json:"workspaceId"`
	autopilot.PostEventInput
}

func (h Handler) serveSessionRoutes(w http.ResponseWriter, r *http.Request, parts []string) {
	if parts[0] == "agents" {
		if r.Method == http.MethodPost {
			h.createSession(w, r, parts[1])
			return
		}
		http.NotFound(w, r)
		return
	}
	switch len(parts) {
	case 1:
		h.serveSessionsCollection(w, r)
	case 2:
		h.serveSessionItem(w, r, parts[1])
	case 3:
		h.serveSessionAction(w, r, parts[1], parts[2])
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) serveSessionsCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		h.listSessions(w, r)
		return
	}
	http.NotFound(w, r)
}

func (h Handler) serveSessionItem(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method == http.MethodGet {
		h.getSession(w, r, sessionID)
		return
	}
	http.NotFound(w, r)
}

func (h Handler) serveSessionAction(w http.ResponseWriter, r *http.Request, sessionID, action string) {
	switch {
	case action == "events" && r.Method == http.MethodPost:
		h.postSessionEvent(w, r, sessionID)
	case action == "stream" && r.Method == http.MethodGet:
		h.streamSession(w, r, sessionID)
	default:
		http.NotFound(w, r)
	}
}

func resolveSessionCaller(ctx context.Context, requestedWorkspace string, write bool, scopes ...openapikey.Scope) (string, string, bool) {
	if mc, isMachine := openapikey.CallerFromContext(ctx); isMachine {
		ws := strings.TrimSpace(requestedWorkspace)
		if ws == "" {
			ws = mc.WorkspaceID
		}
		if ws == "" || ws != mc.WorkspaceID || !hasAnyScope(mc, scopes) {
			return "", "", false
		}
		return ws, "openapi:" + mc.KeyID, true
	}
	if write {
		p, err := authz.RequireWorkspaceWriter(ctx, requestedWorkspace)
		return requestedWorkspace, p.SubjectID, err == nil
	}
	p, err := authz.RequireWorkspace(ctx, requestedWorkspace)
	return requestedWorkspace, p.SubjectID, err == nil
}

func hasAnyScope(mc openapikey.Caller, scopes []openapikey.Scope) bool {
	return slices.ContainsFunc(scopes, mc.HasScope)
}

func allowsMachineAgentInvoke(ctx context.Context, agent autopilot.ManagedAgent) bool {
	mc, isMachine := openapikey.CallerFromContext(ctx)
	if !isMachine {
		return true
	}
	return mc.Allows(openapikey.ScopeAutopilotSessionsInvoke, openapikey.ResourceManagedAgent, agent.ID) ||
		mc.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, agent.Slug) ||
		mc.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, agent.ID)
}

func allowsMachineAgentRefInvoke(ctx context.Context, agentRef string) bool {
	mc, isMachine := openapikey.CallerFromContext(ctx)
	if !isMachine {
		return true
	}
	return mc.Allows(openapikey.ScopeAutopilotSessionsInvoke, openapikey.ResourceManagedAgent, agentRef) ||
		mc.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, agentRef)
}

func resolveAuthorizedAgentForInvoke(ctx context.Context, svc *autopilot.Service, ws, agentRef string) (autopilot.ManagedAgent, error) {
	agent, err := svc.ResolvePublishedAgent(ctx, ws, agentRef)
	if err != nil {
		if _, isMachine := openapikey.CallerFromContext(ctx); isMachine && !allowsMachineAgentRefInvoke(ctx, agentRef) {
			return autopilot.ManagedAgent{}, autopilot.ErrForbidden
		}
		return autopilot.ManagedAgent{}, err
	}
	if !allowsMachineAgentInvoke(ctx, agent) {
		return autopilot.ManagedAgent{}, autopilot.ErrForbidden
	}
	return agent, nil
}

func allowsMachineAgentRead(ctx context.Context, agentID, agentSlug string) bool {
	mc, isMachine := openapikey.CallerFromContext(ctx)
	if !isMachine {
		return true
	}
	return mc.Allows(openapikey.ScopeAutopilotSessionsRead, openapikey.ResourceManagedAgent, agentID) ||
		mc.Allows(openapikey.ScopeAutomationRunsRead, openapikey.ResourceAutomationFlow, agentID) ||
		(agentSlug != "" && mc.Allows(openapikey.ScopeAutomationRunsRead, openapikey.ResourceAutomationFlow, agentSlug))
}

func (h Handler) createSession(w http.ResponseWriter, r *http.Request, agentRef string) {
	body, ok := decodeJSON[createSessionBody](w, r)
	if !ok {
		return
	}
	ws, actorID, allowed := resolveSessionCaller(r.Context(), body.WorkspaceID, true, openapikey.ScopeAutopilotSessionsInvoke, openapikey.ScopeAutomationRunsCreate)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	agent, err := resolveAuthorizedAgentForInvoke(r.Context(), h.Service, ws, agentRef)
	if err != nil {
		fail(w, r, err)
		return
	}
	sess, err := h.Service.CreateSession(r.Context(), ws, agent.ID, actorID, body.CreateSessionInput)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.Created(w, r, sess)
}

func (h Handler) listSessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ws, _, allowed := resolveSessionCaller(r.Context(), q.Get("workspaceId"), false, openapikey.ScopeAutopilotSessionsRead, openapikey.ScopeAutomationRunsRead)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	list, err := h.Service.ListSessions(r.Context(), ws, q.Get("agentId"))
	if err != nil {
		fail(w, r, err)
		return
	}
	filtered := filterSessionsForCaller(r.Context(), list)
	response.List(w, r, http.StatusOK, filtered, len(filtered))
}

func filterSessionsForCaller(ctx context.Context, list []autopilot.Session) []autopilot.Session {
	if _, isMachine := openapikey.CallerFromContext(ctx); !isMachine {
		return list
	}
	out := make([]autopilot.Session, 0, len(list))
	for _, item := range list {
		if allowsMachineAgentRead(ctx, item.AgentID, item.AgentSlug) {
			out = append(out, item)
		}
	}
	return out
}

func (h Handler) getSession(w http.ResponseWriter, r *http.Request, sessionID string) {
	ws, _, allowed := resolveSessionCaller(r.Context(), r.URL.Query().Get("workspaceId"), false, openapikey.ScopeAutopilotSessionsRead, openapikey.ScopeAutomationRunsRead)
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
	response.OK(w, r, sessionDetailResponse{Session: sess, Events: events})
}

func (h Handler) postSessionEvent(w http.ResponseWriter, r *http.Request, sessionID string) {
	body, ok := decodeJSON[postEventBody](w, r)
	if !ok {
		return
	}
	ws, actorID, allowed := resolveSessionCaller(r.Context(), body.WorkspaceID, true, openapikey.ScopeAutopilotSessionsInvoke, openapikey.ScopeAutomationRunsCreate)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	existing, _, err := h.Service.GetSession(r.Context(), ws, sessionID)
	if err != nil {
		fail(w, r, err)
		return
	}
	if !allowsMachineAgentInvoke(r.Context(), autopilot.ManagedAgent{ID: existing.AgentID, Slug: existing.AgentSlug}) {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	sess, err := h.Service.PostSessionEvent(r.Context(), ws, sessionID, actorID, body.PostEventInput)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, sess)
}

func (h Handler) streamSession(w http.ResponseWriter, r *http.Request, sessionID string) {
	ws, _, allowed := resolveSessionCaller(r.Context(), r.URL.Query().Get("workspaceId"), false, openapikey.ScopeAutopilotSessionsRead, openapikey.ScopeAutomationRunsRead)
	if !allowed {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	existing, _, err := h.Service.GetSession(r.Context(), ws, sessionID)
	if err != nil {
		fail(w, r, err)
		return
	}
	if !allowsMachineAgentRead(r.Context(), existing.AgentID, existing.AgentSlug) {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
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
	pumpSessionSSE(w, r, sub)
}

func pumpSessionSSE(w http.ResponseWriter, r *http.Request, sub autopilot.SessionSubscription) {
	sw := sse.Begin(w)
	if err := sw.Event(sse.Event{ID: "0", Type: "snapshot", Data: sub.Snapshot}); err != nil {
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
			_ = sw.Event(sse.Event{ID: strconv.FormatUint(ev.Seq, 10), Type: ev.Kind, Data: ev})
			if ev.Kind == "run.terminal" {
				return
			}
		}
	}
}
