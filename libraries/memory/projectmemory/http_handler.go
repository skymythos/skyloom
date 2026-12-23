package projectmemory

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// NewHTTPHandler exposes the private service-to-service Project Memory API.
func TokenForUser(masterSecret []byte, userID string) (string, error) {
	if len(masterSecret) < 32 || !validPart(userID) {
		return "", ErrInvalid
	}
	encoded := base64.RawURLEncoding.EncodeToString([]byte(userID))
	mac := hmac.New(sha256.New, masterSecret)
	_, _ = mac.Write([]byte("v1." + encoded))
	return "v1." + encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func NewHTTPHandler(backend Backend, masterSecret []byte) (http.Handler, error) {
	if backend == nil || len(masterSecret) < 32 {
		return nil, ErrInvalid
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		userID, ok := userFromToken(masterSecret, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/internal/memory/projects/recall":
			serveRecall(w, r, backend, userID)
		case "/internal/memory/projects/list":
			serveMemoryPage(w, r, backend, userID)
		case "/internal/memory/projects/purge":
			var input struct {
				Scope          Scope  `json:"scope"`
				IdempotencyKey string `json:"idempotencyKey"`
			}
			if !decodeStrict(w, r, &input) {
				return
			}
			if !validScope(input.Scope) || input.Scope.UserID != userID || !validPart(input.IdempotencyKey) {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			purger, ok := backend.(Purger)
			if !ok {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			if !writeBackendError(w, purger.PurgeProjectMemories(r.Context(), input.Scope, input.IdempotencyKey)) {
				return
			}
			_ = json.NewEncoder(w).Encode(struct{}{})
		case "/internal/memory/projects/apply":
			var input Command
			if !decodeStrict(w, r, &input) {
				return
			}
			if !validCommand(input) || input.Scope.UserID != userID {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			memory, err := backend.ApplyProjectMemory(r.Context(), input)
			if !writeBackendError(w, err) {
				return
			}
			_ = json.NewEncoder(w).Encode(struct {
				Memory any `json:"memory"`
			}{memory})
		default:
			http.NotFound(w, r)
		}
	}), nil
}

func userFromToken(master []byte, token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "v1" {
		return "", false
	}
	user, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !validPart(string(user)) {
		return "", false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, master)
	_, _ = mac.Write([]byte("v1." + parts[1]))
	return string(user), subtle.ConstantTimeCompare(signature, mac.Sum(nil)) == 1
}

func decodeStrict(w http.ResponseWriter, r *http.Request, value any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxHTTPBodyBytes+1))
	if err != nil || len(raw) > maxHTTPBodyBytes {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	return true
}
func writeBackendError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return true
	}
	switch {
	case errors.Is(err, ErrForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, ErrInvalid):
		http.Error(w, "invalid request", 400)
	case errors.Is(err, ErrConflict):
		http.Error(w, "conflict", 409)
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", 404)
	default:
		http.Error(w, "unavailable", 503)
	}
	return false
}

func serveRecall(w http.ResponseWriter, r *http.Request, backend Backend, user string) {
	var input struct {
		Scope Scope  `json:"scope"`
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if !decodeStrict(w, r, &input) {
		return
	}
	if !validScope(input.Scope) || input.Scope.UserID != user || strings.TrimSpace(input.Query) == "" || len(input.Query) > 64<<10 || input.Limit < 1 || input.Limit > 100 {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	recaller, ok := backend.(Recaller)
	if !ok {
		writeBackendError(w, ErrUnavailable)
		return
	}
	items, err := recaller.Recall(r.Context(), input.Scope, input.Query, input.Limit)
	if writeBackendError(w, err) {
		_ = json.NewEncoder(w).Encode(struct {
			Items any `json:"items"`
		}{items})
	}
}
