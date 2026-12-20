package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func (host *Host) proxy(writer http.ResponseWriter, request *http.Request, route projectIDERoute, instance *projectIDEInstance) {
	prefix := strings.TrimSpace(request.Header.Get("X-Fusion-Public-Prefix"))
	if prefix == "" {
		prefix = strings.TrimSuffix(request.URL.Path, strings.TrimPrefix(route.suffix, "/editor"))
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(proxyRequest *httputil.ProxyRequest) {
			proxyRequest.Out.URL.Scheme = "http"
			proxyRequest.Out.URL.Host = "code-server"
			proxyRequest.Out.URL.Path = strings.TrimPrefix(route.suffix, "/editor")
			if proxyRequest.Out.URL.Path == "" {
				proxyRequest.Out.URL.Path = "/"
			}
			publicHost := strings.TrimSpace(proxyRequest.In.Header.Get("X-Fusion-Public-Host"))
			if publicHost == "" {
				publicHost = proxyRequest.In.Host
			}
			proxyRequest.Out.Host = publicHost
			proxyRequest.Out.Header.Set("X-Forwarded-Prefix", strings.TrimSuffix(prefix, "/"))
			proxyRequest.Out.Header.Del("Authorization")
			proxyRequest.Out.Header.Del("Cookie")
			for name := range proxyRequest.Out.Header {
				if strings.HasPrefix(strings.ToLower(name), "x-fusion-") {
					proxyRequest.Out.Header.Del(name)
				}
			}
		},
		Transport: instance.process.Transport(),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, proxyErr error) {
			slog.Warn("project code-server proxy failed", "workspace", route.workspaceID, "error", proxyErr)
			http.Error(w, "project IDE upstream unavailable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(writer, request)
}

func (host *Host) registerPreview(writer http.ResponseWriter, request *http.Request, route projectIDERoute, key string) {
	if request.Method != http.MethodPost {
		methodNotAllowed(writer, http.MethodPost)
		return
	}
	var value runnerv1.ProjectPreviewRegistration
	decoder := json.NewDecoder(io.LimitReader(request.Body, 4<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF || !runnerv1.AllowedProjectPreviewPort(value.Port) || !validProjectIDEPreviewRegistration(value, route) {
		http.Error(writer, "invalid preview registration", http.StatusBadRequest)
		return
	}
	if value.PathMode == "" {
		value.PathMode = runnerv1.ProjectPreviewStripBase
	}
	scope := projectIDEPreviewScope{projectKey: key, conversationID: route.conversationID}
	host.mu.Lock()
	if host.quiescing[key] || !host.admissionCurrent(request.Context(), key) {
		host.mu.Unlock()
		http.Error(writer, "project IDE workspace is read only", http.StatusConflict)
		return
	}
	ports := host.previews[scope]
	if ports == nil {
		ports = map[int]runnerv1.ProjectPreviewRegistration{}
		host.previews[scope] = ports
	}
	ports[value.Port] = value
	host.mu.Unlock()
	writeJSON(writer, http.StatusCreated, map[string]any{"port": value.Port})
}

// validProjectIDEPreviewRegistration 只接受当前路由生成的 base，避免将其他会话的路径绑定到本会话端口。
func validProjectIDEPreviewRegistration(value runnerv1.ProjectPreviewRegistration, route projectIDERoute) bool {
	if value.PathMode == "" {
		return value.BasePath == ""
	}
	if value.PathMode != runnerv1.ProjectPreviewStripBase && value.PathMode != runnerv1.ProjectPreviewPreserveBase {
		return false
	}
	want := fmt.Sprintf("/__fusion_preview/workspaces/%s/conversations/%s/ports/%d/", route.workspaceID, route.conversationID, value.Port)
	return value.BasePath == want
}

func (host *Host) proxyPreview(writer http.ResponseWriter, request *http.Request, route projectIDERoute, key string) {
	rest := strings.TrimPrefix(route.suffix, "/preview/")
	portText, _, _ := strings.Cut(rest, "/")
	port, err := strconv.Atoi(portText)
	if err != nil || !runnerv1.AllowedProjectPreviewPort(port) {
		http.NotFound(writer, request)
		return
	}
	registration, release, err := host.acquirePreview(request.Context(), key, route.conversationID, port)
	if err != nil {
		http.Error(writer, "preview port is not available", http.StatusForbidden)
		return
	}
	defer release()
	if host.activity != nil {
		defer host.activity.Begin()()
	}
	upstreamRawPath, upstreamPath, ok := previewUpstreamPaths(request.URL.EscapedPath(), route, portText, registration)
	if !ok {
		http.Error(writer, "invalid preview path", http.StatusBadRequest)
		return
	}
	(&httputil.ReverseProxy{
		Rewrite: previewRewriteFunc(port, upstreamRawPath, upstreamPath),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, proxyErr error) {
			slog.Warn("project preview proxy failed", "workspace", route.workspaceID, "port", port, "error", proxyErr)
			http.Error(w, "preview upstream unavailable", http.StatusBadGateway)
		},
	}).ServeHTTP(writer, request)
}

func previewUpstreamPaths(escapedPath string, route projectIDERoute, portText string, registration runnerv1.ProjectPreviewRegistration) (string, string, bool) {
	// 原始转义路径必须与解码 Path 同步转发，不能把资源名中的 %2F 二次编码成普通分隔符。
	rawPrefix := ProjectIDEPrefix + route.workspaceID + "/conversations/" + route.conversationID + "/preview/" + portText
	if !strings.HasPrefix(escapedPath, rawPrefix) {
		return "", "", false
	}
	rawSuffix := strings.TrimPrefix(escapedPath, rawPrefix)
	if rawSuffix != "" && !strings.HasPrefix(rawSuffix, "/") {
		return "", "", false
	}
	if rawSuffix == "" {
		rawSuffix = "/"
	}
	upstreamRawPath := rawSuffix
	if registration.PathMode == runnerv1.ProjectPreviewPreserveBase {
		upstreamRawPath = strings.TrimSuffix(registration.BasePath, "/") + rawSuffix
	}
	upstreamPath, err := url.PathUnescape(upstreamRawPath)
	if err != nil {
		return "", "", false
	}
	for segment := range strings.SplitSeq(upstreamPath, "/") {
		if segment == "." || segment == ".." {
			return "", "", false
		}
	}
	return upstreamRawPath, upstreamPath, true
}

func previewRewriteFunc(port int, upstreamRawPath, upstreamPath string) func(*httputil.ProxyRequest) {
	return func(proxyRequest *httputil.ProxyRequest) {
		proxyRequest.Out.URL.Scheme = "http"
		proxyRequest.Out.URL.Host = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		proxyRequest.Out.URL.Path = upstreamPath
		proxyRequest.Out.URL.RawPath = upstreamRawPath
		proxyRequest.Out.Host = proxyRequest.Out.URL.Host
		proxyRequest.Out.Header.Del("Authorization")
		proxyRequest.Out.Header.Del("Cookie")
		proxyRequest.Out.Header.Del("Forwarded")
		for name := range proxyRequest.Out.Header {
			lower := strings.ToLower(name)
			if strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "x-fusion-") {
				proxyRequest.Out.Header.Del(name)
			}
		}
	}
}

func validProjectIDEAction(suffix string) bool {
	return suffix == "/status" || suffix == "/open" || suffix == "/commands" || suffix == "/events" || suffix == "/previews" || suffix == "/editor" || strings.HasPrefix(suffix, "/editor/") || strings.HasPrefix(suffix, "/preview/") || strings.HasPrefix(suffix, "/files/")
}

func parseProjectIDERoute(value string) (projectIDERoute, error) {
	rest := strings.TrimPrefix(value, ProjectIDEPrefix)
	parts := strings.SplitN(rest, "/", 4)
	if rest == value || len(parts) != 4 || parts[1] != "conversations" || !validIdentifier(parts[0]) || !validIdentifier(parts[2]) {
		return projectIDERoute{}, errors.New("invalid project IDE route")
	}
	return projectIDERoute{workspaceID: parts[0], conversationID: parts[2], suffix: "/" + parts[3]}, nil
}

func waitProjectIDESocket(ctx context.Context, socketPath string, timeout time.Duration, process *codeServerProjectIDEProcess) error {
	deadline, timer := time.Now().Add(timeout), time.NewTimer(25*time.Millisecond)
	defer timer.Stop()
	for {
		if connection, err := net.DialTimeout("unix", socketPath, 100*time.Millisecond); err == nil {
			_ = connection.Close()
			return nil
		}
		if time.Now().After(deadline) {
			_ = process.Stop()
			return errors.New("project code-server startup deadline exceeded")
		}
		timer.Reset(25 * time.Millisecond)
		select {
		case result := <-process.done:
			if result == nil {
				return errors.New("project code-server exited during startup")
			}
			return fmt.Errorf("project code-server exited during startup: %w", result)
		case <-timer.C:
		case <-ctx.Done():
			_ = process.Stop()
			return ctx.Err()
		}
	}
}

type codeServerProjectIDEProcess struct {
	command   *exec.Cmd
	cancel    context.CancelFunc
	done      chan error
	stopped   chan struct{}
	transport *http.Transport
	stopOnce  sync.Once
}

func (process *codeServerProjectIDEProcess) Transport() http.RoundTripper {
	return process.transport
}

func (process *codeServerProjectIDEProcess) Stop() error {
	process.stopOnce.Do(func() {
		process.transport.CloseIdleConnections()
		process.cancel()
		<-process.done
		close(process.stopped)
	})
	<-process.stopped
	return nil
}

func (process *codeServerProjectIDEProcess) Done() <-chan error { return process.done }

func isIdentifierRune(character rune) bool {
	return (character >= 'a' && character <= 'z') ||
		(character >= 'A' && character <= 'Z') ||
		(character >= '0' && character <= '9') ||
		strings.ContainsRune("._:-", character)
}

func validIdentifier(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 || value == "." || value == ".." {
		return false
	}
	for _, character := range value {
		if !isIdentifierRune(character) {
			return false
		}
	}
	return true
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func methodNotAllowed(writer http.ResponseWriter, method string) {
	writer.Header().Set("Allow", method)
	http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
}

func validFilePath(value string) bool {
	cleaned := path.Clean(value)
	return value != "" && value == cleaned && cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../") && !strings.HasPrefix(cleaned, "/") && !strings.ContainsRune(value, '\x00')
}

func (host *Host) reapIdleLocked(now time.Time) []*projectIDEInstance {
	var retired []*projectIDEInstance
	for key, instance := range host.instances {
		if instance.process != nil && instance.active == 0 && !instance.control.hasDirtyClients() && now.Sub(instance.lastUsed) >= host.idleTTL {
			retired = append(retired, instance)
			delete(host.instances, key)
		}
	}
	return retired
}

func (host *Host) reapIdle() {
	defer host.wait.Done()
	interval := time.Minute
	if host.idleTTL < 2*time.Minute {
		interval = host.idleTTL / 2
	}
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			host.mu.Lock()
			retired := host.reapIdleLocked(time.Now())
			host.mu.Unlock()
			for _, instance := range retired {
				_ = instance.process.Stop()
				_ = instance.control.Close()
			}
		case <-host.closed:
			return
		case <-host.ctx.Done():
			return
		}
	}
}

func (host *Host) forgetWhenDone(key string, process Process) {
	<-process.Done()
	_ = process.Stop()
	host.mu.Lock()
	var control *projectIDEControl
	if instance := host.instances[key]; instance != nil && instance.process == process {
		control = instance.control
		delete(host.instances, key)
	}
	host.mu.Unlock()
	if control != nil {
		_ = control.Close()
	}
}
