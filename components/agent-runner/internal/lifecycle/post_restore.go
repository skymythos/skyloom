package lifecycle

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PostRestorePath 是控制面唤醒内存快照后通知 Runner 刷新凭据与连接池的端点路径。
const PostRestorePath = "/internal/v1/lifecycle/post-restore"

const maxPostRestoreBodyBytes = 1 << 20

// PostRestoreRequest 描述 post-restore 接口接收的 JSON 请求体。
type PostRestoreRequest struct {
	RestoreEpoch uint64            `json:"restoreEpoch"`
	Credentials  map[string]string `json:"credentials"`
}

// PostRestoreResponse 描述 post-restore 接口返回的 JSON 响应体。
type PostRestoreResponse struct {
	Status       string `json:"status"`
	RestoreEpoch uint64 `json:"restoreEpoch"`
	RestoredAt   string `json:"restoredAt"`
}

// PostRestoreConfig 配置 post-restore 处理器所需的身份、凭据目录与状态钩子。
type PostRestoreConfig struct {
	OwnerID       string
	Generation    uint64
	CredentialDir string
	Activity      interface{ Touch() }
	Transports    []*http.Transport
	Now           func() time.Time
}

// PostRestoreHandler 处理恢复后的凭据原子写入、空闲连接清理与幂等/回放校验。
type PostRestoreHandler struct {
	ownerID        string
	generation     uint64
	credentialDir  string
	activity       interface{ Touch() }
	transports     []*http.Transport
	now            func() time.Time
	mu             sync.Mutex
	lastEpoch      uint64
	lastRestoredAt time.Time
}

// NewPostRestoreHandler 创建 post-restore 处理器。
func NewPostRestoreHandler(cfg PostRestoreConfig) *PostRestoreHandler {
	dir := cfg.CredentialDir
	if dir == "" {
		dir = DefaultCredentialDir
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &PostRestoreHandler{
		ownerID:       cfg.OwnerID,
		generation:    cfg.Generation,
		credentialDir: dir,
		activity:      cfg.Activity,
		transports:    append([]*http.Transport(nil), cfg.Transports...),
		now:           now,
	}
}

// ServeHTTP 实现 POST /internal/v1/lifecycle/post-restore。
func (h *PostRestoreHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	req, err := decodePostRestoreRequest(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	statusCode, resp := h.applyRestore(req)
	if statusCode != http.StatusOK {
		http.Error(w, resp.Status, statusCode)
		return
	}
	writePostRestoreJSON(w, resp)
}

func (h *PostRestoreHandler) authorized(r *http.Request) bool {
	if h.ownerID == "" || h.generation == 0 {
		return false
	}
	if r.Header.Get("X-Forwarded-User") != h.ownerID {
		return false
	}
	actualGeneration, err := strconv.ParseUint(strings.TrimSpace(r.Header.Get("X-Fusion-Runtime-Generation")), 10, 64)
	return err == nil && actualGeneration == h.generation
}

func decodePostRestoreRequest(w http.ResponseWriter, r *http.Request) (PostRestoreRequest, error) {
	var req PostRestoreRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPostRestoreBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return PostRestoreRequest{}, errInvalidPostRestorePayload
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return PostRestoreRequest{}, errInvalidPostRestorePayload
	}
	if req.RestoreEpoch == 0 {
		return PostRestoreRequest{}, errInvalidPostRestoreEpoch
	}
	for key := range req.Credentials {
		if err := ValidateCredentialKey(key); err != nil {
			return PostRestoreRequest{}, err
		}
	}
	return req, nil
}

func (h *PostRestoreHandler) applyRestore(req PostRestoreRequest) (int, PostRestoreResponse) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req.RestoreEpoch < h.lastEpoch {
		return http.StatusConflict, PostRestoreResponse{Status: "stale restore epoch"}
	}
	if req.RestoreEpoch == h.lastEpoch {
		return http.StatusOK, PostRestoreResponse{
			Status:       "ok",
			RestoreEpoch: h.lastEpoch,
			RestoredAt:   h.lastRestoredAt.Format(time.RFC3339Nano),
		}
	}
	if err := WriteCredentials(h.credentialDir, req.Credentials); err != nil {
		return http.StatusInternalServerError, PostRestoreResponse{Status: "failed to write credentials"}
	}
	CloseIdleTransports(h.transports...)
	if h.activity != nil {
		h.activity.Touch()
	}
	restoredAt := h.now().UTC()
	h.lastEpoch = req.RestoreEpoch
	h.lastRestoredAt = restoredAt
	return http.StatusOK, PostRestoreResponse{
		Status:       "ok",
		RestoreEpoch: req.RestoreEpoch,
		RestoredAt:   restoredAt.Format(time.RFC3339Nano),
	}
}

func writePostRestoreJSON(w http.ResponseWriter, resp PostRestoreResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(resp)
}

// CloseIdleTransports 清理 http.DefaultTransport 与已注册 Transport 的空闲连接。
func CloseIdleTransports(transports ...*http.Transport) {
	if defaultTransport, ok := http.DefaultTransport.(*http.Transport); ok && defaultTransport != nil {
		defaultTransport.CloseIdleConnections()
	}
	for _, transport := range transports {
		if transport != nil {
			transport.CloseIdleConnections()
		}
	}
}

type postRestoreValidationError string

func (e postRestoreValidationError) Error() string { return string(e) }

const (
	errInvalidPostRestorePayload postRestoreValidationError = "invalid post-restore payload"
	errInvalidPostRestoreEpoch   postRestoreValidationError = "restoreEpoch must be positive"
)
