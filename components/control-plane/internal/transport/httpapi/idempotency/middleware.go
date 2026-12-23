package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const maxRequestBytes = 64 << 20

func Middleware(store Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if next == nil {
			response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "request.handler_unavailable", Info: "The operation handler is unavailable."})
			return
		}
		// This operation returns a plaintext initial password or OpenAPI Key secret
		// exactly once. It must never enter the replay store, even when a client
		// sends an Idempotency-Key out of habit.
		if isPlaintextSecretPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if store == nil || r.Method != http.MethodPost || key == "" {
			next.ServeHTTP(w, r)
			return
		}
		principal, ok := iam.PrincipalFromContext(r.Context())
		if !ok || strings.TrimSpace(principal.SubjectID) == "" {
			response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
			return
		}
		if len(key) > 128 {
			response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.idempotency_key_invalid", Info: "Idempotency-Key exceeds the supported length."})
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
		if err != nil || len(body) > maxRequestBytes {
			response.Failure(w, r, response.Fault{Status: http.StatusRequestEntityTooLarge, Code: "request.body_too_large", Info: "Request body exceeds the supported limit."})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		digestScope := r.Method + "\x00" + r.URL.Path + "\x00" + r.URL.RawQuery + "\x00"
		if machine := r.Header.Get("X-Fusion-Machine-ID"); machine != "" {
			digestScope += "machine:" + machine + "\x00"
		}
		digestBytes := sha256.Sum256(append([]byte(digestScope), body...))
		digest := hex.EncodeToString(digestBytes[:])
		identity := Identity{ActorID: principal.SubjectID, OperationID: r.URL.Path, Key: key}
		replay, err := store.Begin(r.Context(), identity, digest)
		switch {
		case errors.Is(err, ErrConflict):
			response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "request.idempotency_conflict", Info: "Idempotency-Key was already used for another request."})
			return
		case errors.Is(err, ErrInProgress):
			response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "request.idempotency_in_progress", Info: "The idempotent request is still in progress."})
			return
		case err != nil:
			response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "request.idempotency_unavailable", Info: "Idempotency storage is unavailable."})
			return
		case replay != nil:
			w.Header().Set("Content-Type", replay.ContentType)
			w.Header().Set("Idempotency-Replayed", "true")
			w.WriteHeader(replay.Status)
			_, _ = w.Write(replay.Body)
			return
		}
		capture := newRecorder()
		capture.target = w
		next.ServeHTTP(capture, r)
		result := Replay{Status: capture.status, ContentType: capture.header.Get("Content-Type"), Body: capture.body.Bytes()}
		if err = completeHTTPResponse(r.Context(), store, identity, digest, result); err != nil {
			response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "request.idempotency_unavailable", Info: "The operation completed but its idempotency receipt could not be persisted."})
			return
		}
		copyHeader(w.Header(), capture.header)
		w.WriteHeader(capture.status)
		_, _ = w.Write(result.Body)
	})
}

// 删除中断仍需保存本次结果，下一次同命令请求才能继续领域清理。
// 只延长回执持久化，不延长已经取消的业务操作或释放在途命令。
func completeHTTPResponse(ctx context.Context, store Store, identity Identity, digest string, result Replay) error {
	if identity.OperationID != projectPurgePath {
		return store.Complete(ctx, identity, digest, result)
	}
	completionCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return store.Complete(completionCtx, identity, digest, result)
}

type recorder struct {
	target http.ResponseWriter
	header http.Header
	body   bytes.Buffer
	status int
	wrote  bool
}

func newRecorder() *recorder            { return &recorder{header: make(http.Header), status: http.StatusOK} }
func (r *recorder) Header() http.Header { return r.header }

// SetWriteDeadline 只转发连接期限；响应正文仍先缓存并持久记录，不绕过幂等回执。
func (r *recorder) SetWriteDeadline(deadline time.Time) error {
	if r.target == nil {
		return http.ErrNotSupported
	}
	return http.NewResponseController(r.target).SetWriteDeadline(deadline)
}
func (r *recorder) WriteHeader(status int) {
	if r.wrote {
		return
	}
	r.status, r.wrote = status, true
}
func (r *recorder) Write(value []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.body.Write(value)
}

func copyHeader(target, source http.Header) {
	for key, values := range source {
		target[key] = append([]string(nil), values...)
	}
}

func isPlaintextSecretPath(path string) bool {
	switch path {
	case "/api/v1/workspace-access/member-create",
		"/api/v1/team/create-account",
		"/api/v1/openapi-keys/create",
		"/api/v1/openapi-keys/rotate":
		return true
	default:
		return false
	}
}
