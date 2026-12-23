package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// IngressSource is deployment-owned. Producers cannot choose a tenant or identity.
type IngressSource struct {
	WorkspaceID string `json:"workspaceId"`
	Source      string `json:"source"`
	Type        string `json:"type"`
	Secret      string `json:"secret"`
}

// DerivedSources resolves an ingress path the deployment did not configure by
// hand, for objects the Control Plane itself created and secured. It is consulted
// only when the static map misses, so an operator-configured source always wins
// and a derived resolver can never shadow one. A resolver returns false for an
// unknown or disabled object, which the handler answers as 401: an ingress must
// not tell an unauthenticated caller whether an id exists.
type DerivedSources interface {
	ResolveIngressSource(ctx context.Context, path string) (IngressSource, bool)
}

// AcceptedIngress is an optional companion of DerivedSources. Resolution happens
// before the timestamp and the signature are checked, so nothing a resolver does
// there may touch state: an unauthenticated POST would otherwise be able to
// rewrite the owning object's observed schedule. A resolver that keeps
// bookkeeping implements this instead and is called once the event is durably
// accepted, keyed by the source it resolved and the event that landed.
type AcceptedIngress interface {
	IngressAccepted(ctx context.Context, source IngressSource, event automation.Event)
}

type EventIngress struct {
	Queue   *EventQueue
	Sources map[string]IngressSource
	// Derived is optional. It backs the per-object ingress of flow webhooks
	// and flow schedules, whose path and secret are derived from the object
	// rather than listed in FUSION_AUTOMATION_EVENT_SOURCES_JSON.
	// 多个解析器按顺序查询，第一个解析成功的生效；nil 项被跳过。
	Derived []DerivedSources
}

// resolveDerived 按顺序查询派生解析器，返回来源和解析成功的解析器。
func (h EventIngress) resolveDerived(ctx context.Context, path string) (IngressSource, DerivedSources, bool) {
	for _, resolver := range h.Derived {
		if resolver == nil {
			continue
		}
		if source, ok := resolver.ResolveIngressSource(ctx, path); ok {
			return source, resolver, true
		}
	}
	return IngressSource{}, nil, false
}

func (h EventIngress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/hooks/cowork/")
	source, ok := h.Sources[path]
	var resolver DerivedSources
	if !ok {
		source, resolver, ok = h.resolveDerived(r.Context(), path)
	}
	if !ok || len(source.Secret) < 32 || source.WorkspaceID == "" || source.Source == "" || source.Type == "" || source.Source == "cowork" || strings.HasPrefix(source.Source, ConnectorEventSourcePrefix) || reservedRequestSource(source.Source) {
		w.WriteHeader(401)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	timestamp := r.Header.Get("X-Cowork-Timestamp")
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || seconds < time.Now().Unix()-300 || seconds > time.Now().Unix()+300 {
		w.WriteHeader(401)
		return
	}
	mac := hmac.New(sha256.New, []byte(source.Secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(raw)
	signature, err := hex.DecodeString(r.Header.Get("X-Cowork-Signature"))
	if err != nil || !hmac.Equal(mac.Sum(nil), signature) {
		w.WriteHeader(401)
		return
	}
	var input struct {
		ID         string         `json:"id"`
		Subject    string         `json:"subject,omitempty"`
		OccurredAt time.Time      `json:"occurredAt"`
		Data       map[string]any `json:"data"`
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil {
		w.WriteHeader(400)
		return
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		w.WriteHeader(400)
		return
	}
	receipt, err := h.Queue.Accept(r.Context(), automation.Event{ID: input.ID, WorkspaceID: source.WorkspaceID, Source: source.Source, Type: source.Type, Subject: input.Subject, OccurredAt: input.OccurredAt, Data: input.Data})
	if err != nil {
		status := 500
		if err == ErrConflict {
			status = 409
		}
		if err == ErrInvalid {
			status = 400
		}
		w.WriteHeader(status)
		return
	}
	// Only now — after the signature check and after the event is durable — may
	// the resolver record that its object fired.
	if observer, isObserver := resolver.(AcceptedIngress); isObserver {
		observer.IngressAccepted(r.Context(), source, receipt.Event)
	}
	w.Header().Set("Content-Type", "application/json")
	if strings.HasPrefix(path, FlowIngressPathPrefix) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Link", flowWebhookSuccessorLink)
	}
	w.WriteHeader(202)
	_ = json.NewEncoder(w).Encode(map[string]any{"eventId": receipt.Event.ID, "status": receipt.Status})
}
