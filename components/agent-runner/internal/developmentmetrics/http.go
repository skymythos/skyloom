package developmentmetrics

import (
	"encoding/json"
	"net/http"
	"strconv"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/platform/developmentmetrics"
)

// Handler 向控面暴露个人开发机内部只读资源监控快照，严格校验拥有者与运行代次，且不刷新空闲活动计数。
func Handler(runtime *Runtime, owner string, generation uint64) http.Handler {
	expectedGeneration := strconv.FormatUint(generation, 10)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if owner == "" || generation == 0 || r.Header.Get("X-Forwarded-User") != owner || r.Header.Get("X-Fusion-Runtime-Generation") != expectedGeneration {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path != contract.InternalPath {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method_not_allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" {
			http.Error(w, "invalid_query", http.StatusBadRequest)
			return
		}
		snapshot := runtime.Snapshot()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snapshot)
	})
}
