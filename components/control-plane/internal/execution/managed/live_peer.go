package managed

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	managedLiveRoutePath = "/internal/managed-live"
	peerCancelTimeout    = 3 * time.Second
)

// EncodeWorkerID embeds an optional HTTP peer base URL alongside the worker identity in lease_owner.
func EncodeWorkerID(workerName, peerBaseURL string) string {
	name := strings.TrimSpace(workerName)
	if name == "" {
		name = "control-plane-worker"
	}
	peer := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if peer == "" {
		return name
	}
	return name + "|" + peer
}

// ExtractWorkerPeerURL recovers the remote Pod's HTTP base URL from lease_owner if present.
func ExtractWorkerPeerURL(leaseOwner string) string {
	_, peer, ok := strings.Cut(strings.TrimSpace(leaseOwner), "|")
	if !ok {
		return ""
	}
	trimmed := strings.TrimRight(strings.TrimSpace(peer), "/")
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		return ""
	}
	return trimmed
}

type livePeerConfig struct {
	store        Store
	onSubscribed func(wsID, runID string)
	onCancel     func(wsID, runID string)
}

// LivePeerOption configures optional behavior on NewLivePeerHandler.
type LivePeerOption func(*livePeerConfig)

// WithLivePeerStore checks authoritative persisted state after hub registration so a run
// that finished right before subscribe still yields a terminal SSE frame without blocking.
func WithLivePeerStore(store Store) LivePeerOption {
	return func(c *livePeerConfig) {
		c.store = store
	}
}

// WithLivePeerOnSubscribed invokes fn right after LiveHub subscription registration completes.
func WithLivePeerOnSubscribed(fn func(wsID, runID string)) LivePeerOption {
	return func(c *livePeerConfig) {
		c.onSubscribed = fn
	}
}

// WithLivePeerCancel registers a callback invoked when a remote replica cancels an active run.
func WithLivePeerCancel(fn func(wsID, runID string)) LivePeerOption {
	return func(c *livePeerConfig) {
		c.onCancel = fn
	}
}

// NewLivePeerHandler exposes GET (SSE fanout) and POST (cross-replica cancel) at /internal/managed-live.
func NewLivePeerHandler(hub *LiveHub, bearerToken string, opts ...LivePeerOption) http.Handler {
	cfg := parseLivePeerConfig(opts)
	expectedToken := strings.TrimSpace(bearerToken)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if expectedToken == "" || !authorizedBearer(r.Header.Get("Authorization"), expectedToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		wsID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
		runID := strings.TrimSpace(r.URL.Query().Get("run_id"))
		if wsID == "" || runID == "" {
			http.Error(w, "workspace_id and run_id are required", http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			handlePeerCancel(w, hub, cfg.onCancel, wsID, runID)
			return
		}
		if hub == nil {
			http.Error(w, "live hub unavailable", http.StatusServiceUnavailable)
			return
		}
		afterSeq, _ := strconv.ParseUint(strings.TrimSpace(r.URL.Query().Get("after_seq")), 10, 64)
		streamLiveHubSSE(w, r, hub, cfg, wsID, runID, afterSeq)
	})
}

func parseLivePeerConfig(opts []LivePeerOption) livePeerConfig {
	var cfg livePeerConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

func handlePeerCancel(w http.ResponseWriter, hub *LiveHub, onCancel func(string, string), wsID, runID string) {
	if onCancel != nil {
		onCancel(wsID, runID)
	}
	if hub != nil {
		hub.Publish(LiveEvent{
			WorkspaceID: wsID,
			RunID:       runID,
			Kind:        "run.terminal",
			Timestamp:   time.Now().UTC(),
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

// NotifyPeerCancel asks the remote Pod currently holding a run lease to abort local execution immediately.
func NotifyPeerCancel(
	ctx context.Context,
	httpClient *http.Client,
	peerBaseURL, bearerToken, wsID, runID string,
) error {
	base := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if base == "" {
		return fmt.Errorf("%w: empty peer URL", ErrInvalidSpec)
	}
	q := url.Values{}
	q.Set("workspace_id", wsID)
	q.Set("run_id", runID)
	reqCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), peerCancelTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+managedLiveRoutePath+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	if tok := strings.TrimSpace(bearerToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := httpClient
	if client == nil {
		client = safehttp.New(peerCancelTimeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("peer cancel endpoint returned status %d", resp.StatusCode)
	}
	return nil
}

func streamLiveHubSSE(
	w http.ResponseWriter,
	r *http.Request,
	hub *LiveHub,
	cfg livePeerConfig,
	wsID, runID string,
	afterSeq uint64,
) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	ch, cancel := hub.Subscribe(r.Context(), wsID, runID, afterSeq)
	defer cancel()
	if flusher != nil {
		flusher.Flush()
	}
	if drainBufferedLiveEvents(w, flusher, ch) {
		return
	}
	if emitTerminalFromStore(r.Context(), w, flusher, cfg.store, wsID, runID) {
		return
	}
	if cfg.onSubscribed != nil {
		cfg.onSubscribed(wsID, runID)
	}
	forwardLiveEvents(r.Context(), w, flusher, ch)
}

func drainBufferedLiveEvents(w http.ResponseWriter, flusher http.Flusher, ch <-chan LiveEvent) bool {
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return true
			}
			if writeSSELiveEvent(w, flusher, ev) && ev.Kind == "run.terminal" {
				return true
			}
		default:
			return false
		}
	}
}

func forwardLiveEvents(ctx context.Context, w http.ResponseWriter, flusher http.Flusher, ch <-chan LiveEvent) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if writeSSELiveEvent(w, flusher, ev) && ev.Kind == "run.terminal" {
				return
			}
		}
	}
}

func emitTerminalFromStore(
	ctx context.Context,
	w http.ResponseWriter,
	flusher http.Flusher,
	store Store,
	wsID, runID string,
) bool {
	if store == nil {
		return false
	}
	rec, err := store.GetRun(ctx, wsID, runID)
	if err != nil || !rec.State.Terminal() {
		return false
	}
	return writeSSELiveEvent(w, flusher, LiveEvent{
		WorkspaceID: wsID,
		RunID:       runID,
		Kind:        "run.terminal",
		Timestamp:   rec.UpdatedAt,
	})
}

func writeSSELiveEvent(w http.ResponseWriter, flusher http.Flusher, ev LiveEvent) bool {
	raw, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	_, _ = fmt.Fprintf(w, "event: live\ndata: %s\n\n", raw)
	if flusher != nil {
		flusher.Flush()
	}
	return true
}

// SubscribePeerLive opens a cross-Pod SSE stream from the Pod holding the run lease.
func SubscribePeerLive(
	ctx context.Context,
	httpClient *http.Client,
	peerBaseURL, bearerToken, wsID, runID string,
	afterSeq uint64,
) (<-chan LiveEvent, error) {
	base := strings.TrimRight(strings.TrimSpace(peerBaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("%w: empty peer URL", ErrInvalidSpec)
	}
	q := url.Values{}
	q.Set("workspace_id", wsID)
	q.Set("run_id", runID)
	q.Set("after_seq", strconv.FormatUint(afterSeq, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+managedLiveRoutePath+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if strings.TrimSpace(bearerToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	}
	client := httpClient
	if client == nil {
		client = safehttp.NewStreaming()
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("peer live endpoint returned status %d", resp.StatusCode)
	}
	out := make(chan LiveEvent, 64)
	go readPeerSSEStream(ctx, resp, out)
	return out, nil
}

func readPeerSSEStream(ctx context.Context, resp *http.Response, out chan<- LiveEvent) {
	defer close(out)
	defer func() { _ = resp.Body.Close() }()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		var ev LiveEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case out <- ev:
		}
	}
}
