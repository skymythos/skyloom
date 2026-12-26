package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/gitclone"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var (
	cloneParentPattern = regexp.MustCompile(`^repo-[0-9a-f]{16}$`)
	scpRemotePattern   = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)?(?:\[[0-9A-Fa-f:]+\]|[A-Za-z0-9._-]+):([^\s]+)$`)
)

type sessionCloneRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	ProjectID      string `json:"projectId,omitempty"`
	URL            string `json:"url"`
	ProxyURL       string `json:"proxyUrl,omitempty"`
	Branch         string `json:"branch,omitempty"`
	Directory      string `json:"directory,omitempty"`
	Username       string `json:"username,omitempty"`
	Token          string `json:"token,omitempty"`
}

type sessionCloneResponse struct {
	Path string `json:"path"`
}

type sessionCloneError struct {
	Code string `json:"code"`
}

func (handler *sessionWorkspaceHandler) clone(writer http.ResponseWriter, request *http.Request) {
	cloneID := request.URL.Query().Get("cloneId")
	if cloneID != "" && !validSessionIdentifier(cloneID) {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}
	var value sessionCloneRequest
	decoder := json.NewDecoder(io.LimitReader(request.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil || decoder.Decode(&struct{}{}) != io.EOF || !validSessionIdentifier(value.WorkspaceID) || (value.ConversationID == "") == (value.ProjectID == "") || value.ConversationID != "" && !validSessionIdentifier(value.ConversationID) || value.ProjectID != "" && !validSessionIdentifier(value.ProjectID) {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}
	remote, remoteKind, inferredName, ok := validateCloneRemote(value.URL)
	if !ok || !validCloneBranch(value.Branch) || !validCloneCredentials(remoteKind, value.Username, value.Token) {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}
	cloneSource := remote
	if value.ProxyURL != "" {
		proxyRemote, proxyKind, _, proxyOK := validateCloneRemote(value.ProxyURL)
		if !proxyOK || (proxyKind != "http" && proxyKind != "https") {
			writeCloneError(writer, http.StatusBadRequest, "invalid")
			return
		}
		cloneSource = proxyRemote
	}
	directory := value.Directory
	if directory == "" {
		directory = inferredName
	}
	if !validCloneDirectory(directory) {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}

	var repositories *os.Root
	var err error
	if value.ProjectID != "" {
		repositories, err = handler.openProjectRepositories(request.Context(), value.WorkspaceID, value.ProjectID)
	} else {
		repositories, err = handler.openScope(request.Context(), value.WorkspaceID, value.ConversationID, "repositories")
	}
	if err != nil {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}
	defer repositories.Close()
	parent := repositories
	leaf := directory
	if strings.Contains(directory, "/") {
		prefix := path.Dir(directory)
		safe, openErr := safefs.OpenRoot(repositories)
		if openErr != nil {
			writeCloneError(writer, http.StatusInternalServerError, "failed")
			return
		}
		err = safe.MkdirAll(prefix, 0o750)
		_ = safe.Close()
		if err != nil {
			writeCloneError(writer, http.StatusInternalServerError, "failed")
			return
		}
		parent, err = safefs.ScopeRoot(repositories, prefix)
		if err != nil {
			writeCloneError(writer, http.StatusInternalServerError, "failed")
			return
		}
		defer func() { _ = parent.Close() }()
		leaf = path.Base(directory)
	}
	if err = parent.Mkdir(leaf, 0o750); err != nil {
		if errors.Is(err, os.ErrExist) {
			writeCloneError(writer, http.StatusConflict, "existing")
		} else {
			writeCloneError(writer, http.StatusInternalServerError, "failed")
		}
		return
	}
	ownedDirectory, err := parent.Stat(leaf)
	if err != nil {
		_ = parent.Remove(leaf)
		writeCloneError(writer, http.StatusInternalServerError, "failed")
		return
	}
	succeeded := false
	defer func() {
		if succeeded {
			return
		}
		current, statErr := parent.Stat(leaf)
		if statErr == nil && os.SameFile(ownedDirectory, current) {
			_ = parent.RemoveAll(leaf)
		}
	}()
	progress := handler.cloneProgress.begin(cloneID, value.WorkspaceID, value.ConversationID, value.ProjectID, directory, ownedDirectory)
	if progress != nil {
		defer handler.cloneProgress.end(cloneID, progress)
	}
	target, err := safefs.ScopeRoot(parent, leaf)
	if err != nil {
		writeCloneError(writer, http.StatusInternalServerError, "failed")
		return
	}
	defer target.Close()
	cwd, err := target.Open(".")
	if err != nil {
		writeCloneError(writer, http.StatusInternalServerError, "failed")
		return
	}
	defer cwd.Close()
	timeout, budgetErr := handler.cloneRequestTimeout(request)
	if budgetErr != nil {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), timeout)
	defer cancel()
	args := []string{
		"-c", "protocol.allow=never",
		"-c", "protocol.http.allow=always",
		"-c", "protocol.https.allow=always",
		"-c", "protocol.ssh.allow=always",
		"-c", "http.followRedirects=false",
		// 沿用现有 HTTP/1.1 配置；该协议下仍可能 early EOF，不能据此归因于 HTTP/2。
		"-c", "http.version=HTTP/1.1",
		"-c", "credential.helper=",
		"-c", "init.templateDir=",
		"-c", "core.hooksPath=/dev/null",
		"clone", "--no-local", "--progress",
	}
	if value.Branch != "" {
		args = append(args, "--branch", value.Branch)
	}
	args = append(args, "--", cloneSource, ".")
	command := exec.CommandContext(ctx, "git", args...)
	configureCloneCancellation(command)
	configureCloneDirectory(command, cwd, target.Name(), runtime.GOOS)
	askpassFile, err := createAskpass()
	if err != nil {
		writeCloneError(writer, http.StatusInternalServerError, "failed")
		return
	}
	defer func() { _ = askpassFile.Close() }()
	defer func() { _ = os.Remove(askpassFile.Name()) }()
	if runtime.GOOS == "linux" {
		command.ExtraFiles = append(command.ExtraFiles, askpassFile)
	}
	command.Env = cloneEnvironment(value.Username, value.Token, askpassFile.Name())
	if err := configureCloneProxy(command, request.Header); err != nil {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}
	var output limitedCloneOutput
	if handler.activity != nil {
		defer handler.activity.Begin()()
	}
	started := time.Now()
	err = gitclone.Run(ctx, command, &output, &cloneProgressWriter{output: &output, parser: newCloneProgressParser(progress)})
	duration := time.Since(started)
	if ctx.Err() != nil {
		reason := "hard_timeout"
		if request.Context().Err() != nil {
			reason = "parent_cancelled"
		}
		handler.logCloneExit(cloneID, err, duration, reason)
		writeCloneError(writer, http.StatusGatewayTimeout, "timeout")
		return
	}
	if err != nil {
		handler.logCloneExit(cloneID, err, duration, safeCloneExitReason(output.String()))
		status, code := classifyCloneFailure(output.String())
		writeCloneError(writer, status, code)
		return
	}
	if value.ProxyURL != "" {
		// #nosec G204 -- remote is validated by validateCloneRemote and passed after "--".
		resetCmd := exec.CommandContext(ctx, "git", "-C", target.Name(), "remote", "set-url", "origin", "--", remote)
		resetCmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
		if err := resetCmd.Run(); err != nil {
			writeCloneError(writer, http.StatusInternalServerError, "failed")
			return
		}
	}
	succeeded = true
	writeSessionJSON(writer, http.StatusOK, sessionCloneResponse{Path: path.Join("repositories", directory)})
}

// 将传输子进程一起终止，避免 SSH 等子进程在 Git 超时后继续持有管道和凭据。
func configureCloneCancellation(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = 2 * time.Second
	command.Cancel = func() error {
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

func configureCloneDirectory(command *exec.Cmd, directory *os.File, fallback, goos string) {
	if goos == "linux" {
		command.ExtraFiles = []*os.File{directory}
		// os/exec performs chdir before it remaps ExtraFiles. Reference the
		// descriptor number inherited from the parent, which is already valid at
		// that point; ExtraFiles keeps the descriptor in the child fd table.
		command.Dir = "/proc/self/fd/" + strconv.FormatUint(uint64(directory.Fd()), 10)
		return
	}
	// Development tests run on Darwin, where /dev/fd directory descriptors
	// cannot be used as cwd. Production images are Linux and use the held fd.
	command.Dir = fallback
}

func validateCloneRemote(raw string) (string, string, string, bool) {
	if raw == "" || raw != strings.TrimSpace(raw) || strings.HasPrefix(raw, "-") || strings.ContainsAny(raw, "\x00\r\n\t") {
		return "", "", "", false
	}
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "ssh") {
			return "", "", "", false
		}
		if parsed.User != nil {
			_, hasPassword := parsed.User.Password()
			if parsed.Scheme != "ssh" || hasPassword || parsed.User.Username() == "" {
				return "", "", "", false
			}
		}
		name := repositoryName(parsed.Path)
		return raw, parsed.Scheme, name, name != ""
	}
	match := scpRemotePattern.FindStringSubmatch(raw)
	if match == nil || strings.HasPrefix(match[1], "-") {
		return "", "", "", false
	}
	name := repositoryName(match[1])
	return raw, "ssh", name, name != ""
}

func repositoryName(remotePath string) string {
	remotePath = strings.TrimSuffix(strings.TrimRight(remotePath, "/"), ".git")
	return path.Base(remotePath)
}

func validCloneDirectory(value string) bool {
	parts := strings.Split(value, "/")
	return len(parts) <= 2 && (len(parts) == 1 || cloneParentPattern.MatchString(parts[0])) && api.ValidRepositoryDirectoryName(parts[len(parts)-1])
}

func validCloneBranch(value string) bool {
	if value == "" {
		return true
	}
	return value == strings.TrimSpace(value) && len(value) <= 255 && !strings.HasPrefix(value, "-") && !strings.ContainsAny(value, "\x00\r\n\t ~^:?*[") && !strings.Contains(value, "..") && !strings.Contains(value, "@{") && !strings.Contains(value, "//") && !strings.HasPrefix(value, "/") && !strings.HasSuffix(value, "/") && !strings.HasSuffix(value, ".") && !strings.HasSuffix(value, ".lock") && !strings.Contains(value, "\\")
}

func validCloneCredentials(kind, username, token string) bool {
	if strings.ContainsAny(username+token, "\x00\r\n") {
		return false
	}
	if username == "" && token == "" {
		return true
	}
	return kind == "http" || kind == "https"
}

func createAskpass() (*os.File, error) {
	root, err := os.OpenRoot(os.TempDir())
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := os.CreateTemp(root.Name(), ".fusion-git-askpass-")
	if err != nil {
		return nil, err
	}
	name := file.Name()
	if _, err = file.WriteString(cloneAskpassScript()); err == nil {
		err = file.Chmod(0o700)
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		file, err = root.Open(filepath.Base(name))
	}
	if err != nil {
		_ = os.Remove(name)
		return nil, err
	}
	return file, nil
}

func cloneEnvironment(username, token, askpass string) []string {
	environment := make([]string, 0, len(os.Environ())+10)
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		upperName := strings.ToUpper(name)
		if strings.HasPrefix(upperName, "GIT_") || strings.HasPrefix(upperName, "GCM_") || upperName == "SSH_ASKPASS" || upperName == "SSH_ASKPASS_REQUIRE" || upperName == "HTTP_PROXY" || upperName == "HTTPS_PROXY" || upperName == "ALL_PROXY" || upperName == "NO_PROXY" || upperName == "LC_ALL" || upperName == cloneProxyEnvironment {
			continue
		}
		environment = append(environment, value)
	}
	environment = append(environment,
		"LC_ALL=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS_REQUIRE=force",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_SSH_COMMAND=ssh -oBatchMode=yes -oStrictHostKeyChecking=yes",
		"FUSION_GIT_USERNAME="+username,
		"FUSION_GIT_TOKEN="+token,
		"GIT_ASKPASS="+askpass,
	)
	// The script is fixed and contains no credential value. Credentials
	// exist only in the child environment and are never added to argv or Git config.
	return environment
}

type limitedCloneOutput struct {
	mu    sync.Mutex
	value []byte
}

func (output *limitedCloneOutput) Write(value []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	const limit = 64 << 10
	length := len(value)
	if length >= limit {
		output.value = append(output.value[:0], value[length-limit:]...)
		return length, nil
	}
	if excess := len(output.value) + length - limit; excess > 0 {
		copy(output.value, output.value[excess:])
		output.value = output.value[:len(output.value)-excess]
	}
	output.value = append(output.value, value...)
	return length, nil
}

func (output *limitedCloneOutput) String() string {
	output.mu.Lock()
	defer output.mu.Unlock()
	return string(output.value)
}

func classifyCloneFailure(output string) (int, string) {
	value := strings.ToLower(output)
	switch {
	case strings.Contains(value, "host key verification failed"), strings.Contains(value, "remote host identification has changed"), strings.Contains(value, "no hostkey alg"):
		return http.StatusUnprocessableEntity, "host_key"
	case strings.Contains(value, "authentication failed"), strings.Contains(value, "could not read username"), strings.Contains(value, "could not read password"), strings.Contains(value, "permission denied (publickey"), strings.Contains(value, "access denied"):
		return http.StatusUnauthorized, "authentication"
	case strings.Contains(value, "could not resolve host"), strings.Contains(value, "name or service not known"), strings.Contains(value, "connection refused"), strings.Contains(value, "connection timed out"), strings.Contains(value, "network is unreachable"), strings.Contains(value, "unable to access"),
		strings.Contains(value, "connection reset by peer"), strings.Contains(value, "openssl ssl_read"), strings.Contains(value, "gnutls_recv error"), strings.Contains(value, "early eof"), strings.Contains(value, "unexpected disconnect"),
		strings.Contains(value, "rpc failed; curl 18"), strings.Contains(value, "rpc failed; curl 56"), strings.Contains(value, "rpc failed; curl 92"), strings.Contains(value, "send-pack: write error: broken pipe"), strings.Contains(value, "fetch-pack: write error: broken pipe"):
		return http.StatusBadGateway, "network"
	default:
		return http.StatusInternalServerError, "failed"
	}
}

// safeCloneExitReason 只返回代码内固定的类别；原始 Git 输出可能含仓库地址或凭据，不能进入日志。
func safeCloneExitReason(output string) string {
	value := strings.ToLower(output)
	switch {
	case strings.Contains(value, "no space left on device"):
		return "disk_full"
	case strings.Contains(value, "rpc failed; curl 92"), strings.Contains(value, "http/2 stream") && strings.Contains(value, "was not closed cleanly"):
		return "http2_stream_error"
	case strings.Contains(value, "connection reset by peer"):
		return "connection_reset"
	case strings.Contains(value, "openssl ssl_read"), strings.Contains(value, "gnutls_recv error"):
		return "tls_receive_error"
	case strings.Contains(value, "early eof"):
		return "early_eof"
	case strings.Contains(value, "unexpected disconnect"):
		return "unexpected_disconnect"
	case strings.Contains(value, "index-pack failed"), strings.Contains(value, "invalid index-pack output"):
		return "pack_failed"
	case strings.Contains(value, "host key verification failed"), strings.Contains(value, "remote host identification has changed"):
		return "host_key"
	case strings.Contains(value, "authentication failed"), strings.Contains(value, "permission denied (publickey"):
		return "authentication"
	case strings.Contains(value, "could not resolve host"), strings.Contains(value, "name or service not known"):
		return "dns_failed"
	case strings.Contains(value, "connection refused"), strings.Contains(value, "connection timed out"), strings.Contains(value, "network is unreachable"):
		return "connect_failed"
	default:
		return "unknown"
	}
}

func cloneExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// logCloneExit 仅记关联 ID、退出状态、耗时和固定原因；不记录 error、stderr、URL 或凭据。
func (handler *sessionWorkspaceHandler) logCloneExit(id string, err error, duration time.Duration, reason string) {
	logger := handler.cloneLogger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("repository clone process exited", "cloneId", id, "exitCode", cloneExitCode(err), "durationMs", duration.Milliseconds(), "reason", reason)
}

func writeCloneError(writer http.ResponseWriter, status int, code string) {
	writeSessionJSON(writer, status, sessionCloneError{Code: code})
}

func cloneAskpassScript() string {
	return "#!/bin/sh\ncase \"$1\" in\n  *sername*) printf '%s\\n' \"$FUSION_GIT_USERNAME\" ;;\n  *) printf '%s\\n' \"$FUSION_GIT_TOKEN\" ;;\nesac\n"
}
