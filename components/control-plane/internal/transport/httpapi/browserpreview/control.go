package browserpreview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// ControlRequest 为命令绑定当前环境代际，避免旧页面在环境重建后命中同一版本号。
type ControlRequest struct {
	runnerv1.BrowserPreviewCommand
	Generation uint64 `json:"generation"`
}

type runtimeError struct{ status int }

func (e runtimeError) Error() string { return "preview runtime rejected request" }

func (s *Service) status(w http.ResponseWriter, r *http.Request, p iam.Principal, id string, rt Runtime, target *url.URL) {
	result, err := s.readStatus(r.Context(), p, rt, target)
	if err != nil {
		s.failure(w, r, err)
		return
	}
	response.OK(w, r, publicStatus(result, Prefix, id, rt.Generation))
}
func publicStatus(result runnerv1.BrowserPreviewStatus, prefix, id string, generation uint64) Status {
	value := Status{BrowserPreviewStatus: result, Generation: generation}
	if result.State == "running" && validID(result.SessionID) {
		base := prefix + id + "/view/" + strconv.FormatUint(generation, 10) + "/" + result.SessionID + "/"
		resize := "scale"
		if result.ResizeSupported && !result.AgentControl && !result.AgentViewOnly {
			resize = "remote"
		}
		value.ViewURL = base + "vnc.html?autoconnect=true&resize=" + resize + "&path=" + url.QueryEscape(strings.TrimPrefix(base, "/")+"websockify")
		if result.AgentControl || result.AgentViewOnly {
			value.ViewURL += "&view_only=true"
		}
	}
	return value
}
func (s *Service) control(w http.ResponseWriter, r *http.Request, p iam.Principal, id string, rt Runtime, target *url.URL) {
	input, err := decodeCommand(w, r)
	if err != nil {
		fail(w, r, 400, "invalid", "浏览器命令无效")
		return
	}
	if !s.authorizeTarget(r.Context(), p, input.BrowserPreviewCommand) {
		fail(w, r, 403, "forbidden", "无权读取此会话文件")
		return
	}

	if input.Generation != rt.Generation {
		fail(w, r, 409, "runtime_changed", "个人环境已变化，请刷新后重试")
		return
	}
	body, err := json.Marshal(input.BrowserPreviewCommand)
	if err != nil {
		fail(w, r, 400, "invalid", "浏览器命令无效")
		return
	}
	result, err := s.requestStatus(r.Context(), p, rt, target, "control", http.MethodPost, body)
	if err != nil {
		s.failure(w, r, err)
		return
	}
	if input.Action == "stop" {
		s.cancelViews(p.SubjectID, id, rt.Generation, input.SessionID)
	}
	response.OK(w, r, publicStatus(result, Prefix, id, rt.Generation))
}

func (s *Service) authorizeTarget(ctx context.Context, p iam.Principal, input runnerv1.BrowserPreviewCommand) bool {
	if input.Action != "file" && input.WorkspaceID == "" && input.ConversationID == "" {
		return true
	}
	return p.CanAccessWorkspace(input.WorkspaceID) && s.config.AuthorizeFile(ctx, p, input.WorkspaceID, input.ConversationID) == nil
}
func decodeCommand(w http.ResponseWriter, r *http.Request) (ControlRequest, error) {
	var input ControlRequest
	if r.URL.RawQuery != "" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return input, errors.New("JSON required")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return input, err
	}
	if decoder.Decode(new(any)) != io.EOF || !validID(input.OperationID) || input.ExpectedRevision == 0 || input.Generation == 0 {
		return input, errors.New("invalid command")
	}
	switch input.Action {
	case "start", "stop", "heartbeat", "navigate", "text", "file", "agent-enable", "agent-disable":
	default:
		return input, errors.New("invalid action")
	}
	return input, nil
}
func (s *Service) readStatus(ctx context.Context, p iam.Principal, rt Runtime, target *url.URL) (runnerv1.BrowserPreviewStatus, error) {
	return s.requestStatus(ctx, p, rt, target, "status", http.MethodGet, nil)
}
func (s *Service) requestStatus(ctx context.Context, p iam.Principal, rt Runtime, target *url.URL, suffix, method string, body []byte) (runnerv1.BrowserPreviewStatus, error) {
	var result runnerv1.BrowserPreviewStatus
	endpoint := *target
	endpoint.Path = runtimePrefix + suffix
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	runtimeHeaders(req, p, rt)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return result, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return result, runtimeError{res.StatusCode}
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 64<<10))
	if err = decoder.Decode(&result); err != nil {
		return result, err
	}
	if decoder.Decode(new(any)) != io.EOF || result.Revision == 0 {
		return result, errors.New("invalid runtime status")
	}
	return result, nil
}
func runtimeHeaders(r *http.Request, p iam.Principal, rt Runtime) {
	r.Header.Set("X-Forwarded-User", p.SubjectID)
	r.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(rt.Generation, 10))
	if rt.BearerToken != "" {
		r.Header.Set("Authorization", "Bearer "+rt.BearerToken)
	}
}
func (s *Service) failure(w http.ResponseWriter, r *http.Request, err error) {
	status, code, info := 502, "unavailable", "浏览器服务暂时不可用"
	if fault, ok := errors.AsType[runtimeError](err); ok {
		switch fault.status {
		case 404:
			status, code, info = 503, "runtime_upgrade_required", "当前环境不支持浏览器预览，请升级运行时"
		case 400:
			status, code, info = 400, "invalid", "浏览器命令或文件路径无效"
		case 403:
			status, code, info = 403, "forbidden", "无权访问浏览器预览"
		case 409:
			status, code, info = 409, "conflict", "浏览器状态已变化，请刷新后重试"
		case http.StatusNotImplemented:
			status, code, info = 503, "runtime_upgrade_required", "当前环境不支持 Skybot 浏览器控制，请升级运行时"
		}
	}
	fail(w, r, status, code, info)
}
