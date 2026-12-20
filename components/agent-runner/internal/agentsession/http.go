package agentsession

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (m *Manager) Handler() http.Handler { return http.HandlerFunc(m.serveHTTP) }
func (m *Manager) serveHTTP(w http.ResponseWriter, r *http.Request) {
	gen, e := strconv.ParseUint(strings.TrimSpace(r.Header.Get("X-Fusion-Runtime-Generation")), 10, 64)
	if r.Header.Get("X-Forwarded-User") != m.cfg.OwnerID || e != nil || gen != m.cfg.Generation {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case agentbotv1.ConfigurationPath:
		if r.Method != http.MethodPost {
			method(w, http.MethodPost)
			return
		}
		m.configuration(w, r, gen)
	case agentbotv1.RunPath:
		if r.Method != http.MethodPost {
			method(w, http.MethodPost)
			return
		}
		m.run(w, r, gen)
	case agentbotv1.PermissionPath:
		if r.Method != http.MethodPost {
			method(w, http.MethodPost)
			return
		}
		m.permission(w, r, gen)
	case agentbotv1.SidecarRunPath:
		if r.Method != http.MethodPost {
			method(w, http.MethodPost)
			return
		}
		m.sidecarRun(w, r, gen)
	default:
		http.NotFound(w, r)
	}
}
func method(w http.ResponseWriter, v string) {
	w.Header().Set("Allow", v)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func (m *Manager) run(w http.ResponseWriter, req *http.Request, generation uint64) {
	var in agentbotv1.RunRequest
	if decode(req, &in) != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "stream unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	started := false
	err := m.Run(req.Context(), req.Header.Get("X-Forwarded-User"), generation, in, func(event agentbotv1.Event) error {
		started = true
		if err := json.NewEncoder(w).Encode(event); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	})
	if err != nil && !started {
		writeRequestError(w, err)
	}
}

func writeRequestError(w http.ResponseWriter, err error) {
	var failure *requestError
	if errors.As(err, &failure) {
		status := http.StatusInternalServerError
		switch failure.kind {
		case requestForbidden:
			status = http.StatusForbidden
		case requestInvalid:
			status = http.StatusBadRequest
		case requestConflict:
			status = http.StatusConflict
		case requestStorage:
			status = http.StatusInsufficientStorage
		}
		http.Error(w, failure.message, status)
		return
	}
	http.Error(w, "native runtime unavailable", http.StatusInternalServerError)
}

func (m *Manager) permission(w http.ResponseWriter, r *http.Request, generation uint64) {
	var in agentbotv1.PermissionResponse
	if decode(r, &in) != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if err := m.Permission(r.Context(), r.Header.Get("X-Forwarded-User"), generation, in); err != nil {
		writeRequestError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
