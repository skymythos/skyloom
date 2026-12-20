package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

type managedExecutionEngine interface {
	Start(context.Context, managedrole.StartRequest, string) (managedrole.Execution, error)
	Get(context.Context, managedrole.GetRequest) (managedrole.Execution, error)
}

type managedExecutionRecord struct {
	Content         []contentv1.Part         `json:"content,omitempty"`
	UIArtifacts     []managedrole.UIArtifact `json:"uiArtifacts,omitempty"`
	CancelRequested bool                     `json:"cancelRequested,omitempty"`
	NoFutureAccept  bool                     `json:"noFutureAccept,omitempty"`
	ExecutionID     string                   `json:"executionId"`
	InvocationID    string                   `json:"invocationId"`
	WorkspaceID     string                   `json:"workspaceId"`
	ConversationID  string                   `json:"conversationId"`
	RequestDigest   string                   `json:"requestDigest"`
	State           managedrole.State        `json:"state"`
	Text            string                   `json:"text,omitempty"`
	ErrorCode       string                   `json:"errorCode,omitempty"`
}

func (r managedExecutionRecord) MarshalJSON() ([]byte, error) {
	type recordJSON managedExecutionRecord
	var content *[]contentv1.Part
	if r.Content != nil {
		content = &r.Content
	}
	return json.Marshal(struct {
		Content *[]contentv1.Part `json:"content,omitempty"`
		*recordJSON
	}{Content: content, recordJSON: (*recordJSON)(&r)})
}

type managedExecutionHandler struct {
	ownerID string
	root    string
	engine  managedExecutionEngine
	mu      sync.Mutex
}

// NewManagedExecutionHandler 绑定执行引擎与请求回执账本，统一重试和范围校验。
func NewManagedExecutionHandler(root, ownerID string, engine managedExecutionEngine) http.Handler {
	return &managedExecutionHandler{root: filepath.Clean(root), ownerID: strings.TrimSpace(ownerID), engine: engine}
}

func (h *managedExecutionHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	generation, err := strconv.ParseUint(strings.TrimSpace(r.Header.Get("X-Fusion-Runtime-Generation")), 10, 64)
	if h.ownerID == "" || r.Header.Get("X-Forwarded-User") != h.ownerID || generation == 0 || err != nil || h.engine == nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == managedrole.CancelPath:
		h.cancel(w, r)
	case r.Method == http.MethodPost && r.URL.Path == managedrole.StartPath:
		h.start(w, r)
	case r.Method == http.MethodGet && r.URL.Path == managedrole.GetPath:
		h.get(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *managedExecutionHandler) start(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, managedrole.MaxBody+1))
	var request managedrole.StartRequest
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err != nil || len(raw) > managedrole.MaxBody || decoder.Decode(&request) != nil || request.Validate() != nil {
		http.Error(w, "invalid managed execution", http.StatusBadRequest)
		return
	}
	if request.WorkspaceID == "" || request.ConversationID == "" {
		http.Error(w, "invalid managed execution", http.StatusBadRequest)
		return
	}
	if request.LocalCLI != nil {
		http.Error(w, "model source does not match execution target", http.StatusConflict)
		return
	}
	if request.MemoryContext != nil && request.MemoryContext.OwnerID != h.ownerID {
		http.Error(w, "memory context owner mismatch", http.StatusForbidden)
		return
	}
	digest := nonSecretRequestDigest(request)
	h.mu.Lock()
	defer h.mu.Unlock()
	unlock, err := h.lockLedger(r.Context())
	if err != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusServiceUnavailable)
		return
	}
	defer unlock()
	if blocked, readErr := h.readRecord(managedrole.ExecutionID(request.InvocationID)); readErr == nil && blocked.CancelRequested {
		if blocked.WorkspaceID != request.WorkspaceID || blocked.ConversationID != request.ConversationID {
			http.Error(w, "managed execution conflict", http.StatusConflict)
			return
		}
		writeManagedJSON(w, http.StatusOK, blocked.execution())
		return
	} else if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		http.Error(w, "managed execution ledger unavailable", http.StatusServiceUnavailable)
		return
	}
	if record, found, readErr := h.findByInvocation(request.InvocationID); readErr != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusInternalServerError)
		return
	} else if found {
		if record.RequestDigest != digest || record.WorkspaceID != request.WorkspaceID || record.ConversationID != request.ConversationID {
			http.Error(w, "managed execution conflict", http.StatusConflict)
			return
		}
		if record.State == managedrole.StateWorking || record.State == managedrole.StateInputRequired {
			workspace := h.workspace(request.WorkspaceID, request.ConversationID)
			value, resumeErr := h.engine.Start(r.Context(), request, workspace)
			if resumeErr != nil || value.ExecutionID != record.ExecutionID || value.Validate() != nil {
				http.Error(w, "managed execution unavailable", http.StatusServiceUnavailable)
				return
			}
			record.UIArtifacts = value.UIArtifacts
			record.Content = chatcontent.Clone(value.Content)
			record.State, record.Text, record.ErrorCode = value.State, value.Text, value.ErrorCode
			if writeErr := h.writeRecord(record); writeErr != nil {
				http.Error(w, "managed execution ledger unavailable", http.StatusInternalServerError)
				return
			}
		}
		writeManagedJSON(w, http.StatusOK, record.execution())
		return
	}
	// 旧格式只用于识别升级前已存在的回执；新的托管角色执行必须带冻结的 MemoryContext，
	// 不允许把新请求降级成旧格式或带旧摘要启动。
	if request.AgentID != "" && request.MemoryContext == nil {
		http.Error(w, "memory context required", http.StatusBadRequest)
		return
	}
	workspace := h.workspace(request.WorkspaceID, request.ConversationID)
	value, startErr := h.engine.Start(r.Context(), request, workspace)
	if startErr != nil || value.Validate() != nil {
		http.Error(w, "managed execution unavailable", http.StatusServiceUnavailable)
		return
	}
	record := managedExecutionRecord{Content: chatcontent.Clone(value.Content), UIArtifacts: value.UIArtifacts, ExecutionID: value.ExecutionID, InvocationID: request.InvocationID, WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, RequestDigest: digest, State: value.State, Text: value.Text, ErrorCode: value.ErrorCode}
	if err = h.writeRecord(record); err != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusInternalServerError)
		return
	}
	writeManagedJSON(w, http.StatusAccepted, value)
}

func (h *managedExecutionHandler) get(w http.ResponseWriter, r *http.Request) {
	request := managedrole.GetRequest{WorkspaceID: r.URL.Query().Get("workspaceId"), ConversationID: r.URL.Query().Get("conversationId"), ExecutionID: r.URL.Query().Get("executionId")}
	if request.Validate() != nil {
		http.Error(w, "invalid managed execution", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	unlock, err := h.lockLedger(r.Context())
	if err != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusServiceUnavailable)
		return
	}
	defer unlock()
	record, err := h.readRecord(request.ExecutionID)
	if err != nil || record.WorkspaceID != request.WorkspaceID || record.ConversationID != request.ConversationID {
		http.Error(w, "managed execution not found", http.StatusNotFound)
		return
	}
	if record.NoFutureAccept {
		writeManagedJSON(w, http.StatusOK, record.execution())
		return
	}
	value, err := h.engine.Get(r.Context(), request)
	if err != nil || value.Validate() != nil || value.ExecutionID != record.ExecutionID {
		http.Error(w, "managed execution unavailable", http.StatusServiceUnavailable)
		return
	}
	record.UIArtifacts = value.UIArtifacts
	record.Content = chatcontent.Clone(value.Content)
	record.State, record.Text, record.ErrorCode = value.State, value.Text, value.ErrorCode
	if err = h.writeRecord(record); err != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusInternalServerError)
		return
	}
	writeManagedJSON(w, http.StatusOK, value)
}

func (h *managedExecutionHandler) ledgerDir() string {
	return filepath.Join(h.root, ".fusion", "managed-role-executions")
}
func (h *managedExecutionHandler) workspace(workspaceID, conversationID string) string {
	return filepath.Join(h.root, "sessions", workspaceID, conversationID)
}
func (h *managedExecutionHandler) recordPath(id string) string {
	return filepath.Join(h.ledgerDir(), id+".json")
}
func (h *managedExecutionHandler) readRecord(id string) (managedExecutionRecord, error) {
	raw, err := os.ReadFile(h.recordPath(id))
	var value managedExecutionRecord
	if err == nil {
		err = json.Unmarshal(raw, &value)
	}
	return value, err
}
func (h *managedExecutionHandler) findByInvocation(id string) (managedExecutionRecord, bool, error) {
	entries, err := os.ReadDir(h.ledgerDir())
	if errors.Is(err, os.ErrNotExist) {
		return managedExecutionRecord{}, false, nil
	}
	if err != nil {
		return managedExecutionRecord{}, false, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		value, readErr := h.readRecord(strings.TrimSuffix(entry.Name(), ".json"))
		if readErr != nil {
			return managedExecutionRecord{}, false, readErr
		}
		if value.InvocationID == id {
			return value, true, nil
		}
	}
	return managedExecutionRecord{}, false, nil
}
func (h *managedExecutionHandler) writeRecord(value managedExecutionRecord) error {
	if err := os.MkdirAll(h.ledgerDir(), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(h.ledgerDir(), ".execution-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(raw)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, h.recordPath(value.ExecutionID)); err != nil {
		return err
	}
	dir, err := os.Open(h.ledgerDir())
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (r managedExecutionRecord) execution() managedrole.Execution {
	content := chatcontent.Clone(r.Content)
	if content == nil && r.State == managedrole.StateCompleted {
		artifacts := make([]contentv1.Artifact, 0, len(r.UIArtifacts))
		for _, artifact := range r.UIArtifacts {
			artifacts = append(artifacts, contentv1.Artifact{ToolCallID: artifact.ToolCallID, Candidate: artifact.Candidate})
		}
		content = chatcontent.FromResult(r.Text, artifacts)
	}
	return managedrole.Execution{Content: content, UIArtifacts: r.UIArtifacts, ExecutionID: r.ExecutionID, State: r.State, Text: r.Text, ErrorCode: r.ErrorCode, NoFutureAccept: r.NoFutureAccept}
}

// 取消与延迟 Start 在同一个持久账本锁下排序，包括同目录内的不同进程。
func (h *managedExecutionHandler) lockLedger(ctx context.Context) (func(), error) {
	dir := filepath.Join(h.root, ".fusion")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "managed-role-executions.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
func nonSecretRequestDigest(value managedrole.StartRequest) string {
	// Only immutable logical invocation and frozen instruction context participate.
	// Refreshed model credentials and transport leases may change on retries.
	stable := struct {
		InvocationID, WorkspaceID, ConversationID, SessionID, ReleaseID, ReleaseDigest, RolePrompt, Instruction string
	}{value.InvocationID, value.WorkspaceID, value.ConversationID, value.SessionID, value.ReleaseID, value.ReleaseDigest, value.RolePrompt, value.Instruction}
	raw, _ := json.Marshal(stable)
	if value.InstructionContext != "" {
		raw = append(append(raw, 0), value.InstructionContext...)
	}
	if value.RuntimeID != "" {
		binding, _ := json.Marshal(struct{ RuntimeID, GatewayID, ModelID string }{value.RuntimeID, value.Model.GatewayID, value.Model.ModelID})
		raw = append(raw, binding...)
	}
	// 空 MemoryContext 保持历史摘要，升级前的在途执行仍可识别；新格式换 scope/文本/摘要必然冲突。
	if value.MemoryContext != nil {
		raw = append(append(raw, 0), value.MemoryContext.Identity()...)
	}
	if value.LocalCLI != nil {
		local, _ := json.Marshal(value.LocalCLI)
		raw = append(append(raw, 0), local...)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func writeManagedJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *managedExecutionHandler) cancel(w http.ResponseWriter, r *http.Request) {
	var request managedrole.GetRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || request.Validate() != nil {
		http.Error(w, "invalid member cancellation", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	unlock, err := h.lockLedger(r.Context())
	if err != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusServiceUnavailable)
		return
	}
	defer unlock()
	record, err := h.readRecord(request.ExecutionID)
	if errors.Is(err, os.ErrNotExist) {
		// 引擎可能已接受但尚未写 HTTP 回执，必须先查原执行，不能仅凭回执缺失作结论。
		value, probeErr := h.engine.Get(r.Context(), request)
		if probeErr == nil && value.Validate() == nil && value.ExecutionID == request.ExecutionID {
			record = managedExecutionRecord{Content: chatcontent.Clone(value.Content), UIArtifacts: value.UIArtifacts, ExecutionID: request.ExecutionID, WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, State: value.State, Text: value.Text, ErrorCode: value.ErrorCode}
		} else if errors.Is(probeErr, os.ErrNotExist) {
			record = managedExecutionRecord{UIArtifacts: value.UIArtifacts, ExecutionID: request.ExecutionID, WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, State: managedrole.StateFailed, ErrorCode: "cancelled_before_accept", CancelRequested: true, NoFutureAccept: true}
		} else {
			http.Error(w, "member cancellation unavailable", http.StatusServiceUnavailable)
			return
		}
	} else if err != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusServiceUnavailable)
		return
	}
	if record.WorkspaceID != request.WorkspaceID || record.ConversationID != request.ConversationID {
		http.Error(w, "member execution not found", http.StatusNotFound)
		return
	}
	record.CancelRequested = true
	if err = h.writeRecord(record); err != nil {
		http.Error(w, "managed execution ledger unavailable", http.StatusServiceUnavailable)
		return
	}
	if record.NoFutureAccept {
		writeManagedJSON(w, http.StatusOK, record.execution())
		return
	}
	engine, ok := h.engine.(interface {
		Cancel(context.Context, managedrole.GetRequest) error
	})
	if !ok {
		http.Error(w, "member cancellation unavailable", http.StatusConflict)
		return
	}
	if err = engine.Cancel(r.Context(), request); err != nil {
		http.Error(w, "member cancellation unavailable", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
