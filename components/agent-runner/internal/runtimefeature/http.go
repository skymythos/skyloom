package runtimefeature

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

const Prefix = "/internal/v1/runtime-features/browser"

// Handler 对精确用户和运行代次鉴权；请求只含领域动作，不接受命令、路径或下载 URL。
func Handler(manager *Manager, owner string, generation uint64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if owner == "" || generation == 0 || r.Header.Get("X-Forwarded-User") != owner || r.Header.Get("X-Fusion-Runtime-Generation") != strconv.FormatUint(generation, 10) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if manager == nil {
			http.Error(w, "feature_unavailable", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != Prefix {
			http.NotFound(w, r)
			return
		}
		var result contract.Status
		var err error
		switch r.Method {
		case http.MethodGet:
			result, err = manager.Status()
		case http.MethodPost:
			result, err = applyHTTPCommand(manager, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method_not_allowed", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
}

func applyHTTPCommand(manager *Manager, request *http.Request) (contract.Status, error) {
	var input contract.Command
	decoder := json.NewDecoder(io.LimitReader(request.Body, 1025))
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF {
		return contract.Status{}, ErrInvalid
	}
	return manager.Apply(input)
}

func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalid):
		http.Error(w, "invalid_command", http.StatusBadRequest)
	case errors.Is(err, ErrConflict), errors.Is(err, ErrNotInstalled), errors.Is(err, ErrBrowserInUse):
		http.Error(w, "feature_conflict", http.StatusConflict)
	default:
		http.Error(w, "feature_unavailable", http.StatusServiceUnavailable)
	}
}

// Root 固定到个人持久 HOME，与会话或项目工作目录无关。
func Root(home string) string {
	return strings.TrimRight(home, "/") + "/.fusion/runtime-features/browser"
}
