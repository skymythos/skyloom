package sandboxdiagnostic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	maxTasks = 256
	taskTTL  = 15 * time.Minute
)

type handler struct {
	executor  Executor
	artifacts ArtifactProvider
	authorize func(context.Context, Request) error
	mu        sync.Mutex
	tasks     map[string]*execution
}

// NewHandler 创建同步 A2A JSONRPC 诊断端点；nil 授权器或执行器使请求失败关闭。
// 同一 DelegationID 的相同输入复用结果，变参返回冲突；HTTP 取消传播至首次执行。
// 已完成结果最多缓存 15 分钟，共保存最多 256 个任务；满额优先淘汰完成项，全在运行时拒绝新任务。
func NewHandler(executor Executor, authorize func(context.Context, Request) error) http.Handler {
	return &handler{executor: executor, authorize: authorize, tasks: make(map[string]*execution)}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("A2A-Version", "1.0")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var envelope rpcRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil || json.Unmarshal(raw, &envelope) != nil {
		writeRPC(w, nil, nil, &RPCError{-32700, "invalid JSON request"})
		return
	}
	var id string
	if envelope.JSONRPC != "2.0" || json.Unmarshal(envelope.ID, &id) != nil || !validIdentifier(id) {
		writeRPC(w, envelope.ID, nil, &RPCError{-32600, "invalid JSONRPC request"})
		return
	}
	var result any
	var rpcErr *RPCError
	switch envelope.Method {
	case "SendMessage":
		result, rpcErr = h.send(r, id, envelope.Params)
	case "GetTask", "CancelTask":
		result, rpcErr = h.taskOperation(r, id, envelope.Method, envelope.Params)
	case artifactListMethod, artifactReadMethod, artifactAckMethod:
		result, rpcErr = h.artifactOperation(r, id, envelope.Method, envelope.Params)
	default:
		rpcErr = &RPCError{-32601, "method not found"}
	}
	writeRPC(w, envelope.ID, result, rpcErr)
}

func (h *handler) allowed(r *http.Request, request Request) bool {
	return h.authorize != nil && validIdentifier(r.Header.Get(UserHeader)) &&
		r.Header.Get(UserHeader) == request.UserID && h.authorize(r.Context(), cloneRequest(request)) == nil
}

func (h *handler) send(r *http.Request, id string, raw json.RawMessage) (any, *RPCError) {
	request, invalid := decodeMessage(id, raw)
	if invalid != nil {
		return nil, invalid
	}
	if !h.allowed(r, request) {
		return nil, &RPCError{-32001, "diagnostic access denied"}
	}
	if h.executor == nil {
		return nil, &RPCError{-32603, "diagnostic executor unavailable"}
	}
	task, owner, rpcErr := h.acquire(r.Context(), request)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if owner {
		h.execute(task)
	} else {
		select {
		case <-task.done:
		case <-r.Context().Done():
			return nil, &RPCError{-32002, "diagnostic request canceled"}
		}
	}
	return struct {
		Task Task `json:"task"`
	}{h.snapshot(task)}, nil
}

func (h *handler) taskOperation(r *http.Request, id, method string, raw json.RawMessage) (any, *RPCError) {
	var params taskParams
	if json.Unmarshal(raw, &params) != nil || params.ID != id {
		return nil, &RPCError{-32602, "invalid task parameters"}
	}
	h.mu.Lock()
	h.prune(time.Now())
	task := h.tasks[id]
	h.mu.Unlock()
	if task == nil {
		return nil, &RPCError{-32001, "diagnostic access denied"}
	}
	if !h.allowed(r, task.request) {
		return nil, &RPCError{-32001, "diagnostic access denied"}
	}
	if method == "CancelTask" {
		h.mu.Lock()
		if task.state != stateWorking && task.state != stateCanceled {
			h.mu.Unlock()
			return nil, &RPCError{-32003, "task is not cancelable"}
		}
		if task.state == stateWorking {
			task.state = stateCanceled
			task.cancel()
		}
		h.mu.Unlock()
	}
	return h.snapshot(task), nil
}

func writeRPC(w http.ResponseWriter, id json.RawMessage, result any, rpcErr *RPCError) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	response := rpcResponse{JSONRPC: "2.0", ID: id, Error: rpcErr}
	if rpcErr == nil {
		response.Result, _ = json.Marshal(result)
	}
	// 客户端断连时写失败无法再通过当前连接返回；不得因此启动后台重试。
	_ = json.NewEncoder(w).Encode(response)
}

func cloneRequest(request Request) Request {
	request.History = append([]Message(nil), request.History...)
	request.Methods = cloneExecutableScripts(request.Methods)
	if request.Model != nil {
		model := *request.Model
		request.Model = &model
	}
	return request
}
