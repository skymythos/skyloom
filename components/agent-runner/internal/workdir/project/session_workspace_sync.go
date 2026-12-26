package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type repositorySyncResult struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
}

// 同步仅更新远端跟踪引用，不 checkout、合并或覆盖项目工作区的本地修改。
// 新 Thread 从这个远端提交创建自己的分支；已有 Thread 的冻结基线不变。
func (handler *sessionWorkspaceHandler) syncRepository(writer http.ResponseWriter, request *http.Request) {
	var value sessionCloneRequest
	decoder := json.NewDecoder(io.LimitReader(request.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(&struct{}{}) != io.EOF || !validRepositorySyncRequest(value) {
		writeCloneError(writer, http.StatusBadRequest, "invalid")
		return
	}
	if handler.activity != nil {
		defer handler.activity.Begin()()
	}
	result, err := handler.syncProjectRepository(request, value)
	if err != nil {
		writeCloneError(writer, http.StatusConflict, "repository_sync_failed")
		return
	}
	writeSessionJSON(writer, http.StatusOK, result)
}

func validRepositorySyncRequest(value sessionCloneRequest) bool {
	_, kind, _, ok := validateCloneRemote(value.URL)
	if !ok || kind != "https" && kind != "http" || !validCloneCredentials(kind, value.Username, value.Token) {
		return false
	}
	if value.ProxyURL != "" {
		_, proxyKind, _, proxyOK := validateCloneRemote(value.ProxyURL)
		if !proxyOK || (proxyKind != "http" && proxyKind != "https") {
			return false
		}
	}
	return validSessionIdentifier(value.WorkspaceID) && validSessionIdentifier(value.ProjectID) && value.ConversationID == "" &&
		validCloneDirectory(value.Directory) && (value.Branch == "" || api.ValidGitBranch(value.Branch))
}

func (handler *sessionWorkspaceHandler) syncProjectRepository(request *http.Request, value sessionCloneRequest) (repositorySyncResult, error) {
	repositories, err := handler.openProjectRepositories(request.Context(), value.WorkspaceID, value.ProjectID)
	if err != nil {
		return repositorySyncResult{}, err
	}
	defer func() { _ = repositories.Close() }()
	directory := filepath.Join(repositories.Name(), filepath.FromSlash(value.Directory))
	reader, err := newTrustedRepositoryReader(request.Context(), directory, repositories.Name())
	if err != nil {
		return repositorySyncResult{}, err
	}
	defer func() { _ = reader.Close() }()
	timeout, err := handler.cloneRequestTimeout(request)
	if err != nil {
		return repositorySyncResult{}, err
	}
	ctx, cancel := context.WithTimeout(request.Context(), timeout)
	defer cancel()
	branch, err := syncRemoteBranch(ctx, reader, value, request.Header)
	if err != nil {
		return repositorySyncResult{}, err
	}
	head, err := reader.Run(ctx, "rev-parse", "--verify", "refs/remotes/origin/"+branch+"^{commit}")
	if err != nil {
		return repositorySyncResult{}, err
	}
	if err = importSyncedRepository(ctx, reader, branch); err != nil {
		return repositorySyncResult{}, err
	}
	result := repositorySyncResult{Path: "repositories/" + value.Directory, Branch: branch, Head: strings.TrimSpace(string(head))}
	if err = saveRepositorySync(handler.root, value, result); err != nil {
		return repositorySyncResult{}, err
	}
	return result, nil
}

func syncRemoteBranch(ctx context.Context, reader *trustedRepositoryReader, value sessionCloneRequest, header http.Header) (string, error) {
	branches := []string{value.Branch}
	if value.Branch == "" {
		branches = []string{"main", "master"}
	}
	fetchURL := value.URL
	if value.ProxyURL != "" {
		fetchURL = value.ProxyURL
	}
	args := append([]string{"ls-remote", "--heads", "--", fetchURL}, branches...)
	output, err := runRepositorySyncNetwork(ctx, reader, value, header, args)
	if err != nil {
		return "", err
	}
	branch, err := selectRemoteBaseBranch(string(output), branches)
	if err != nil {
		return "", err
	}
	_, err = runRepositorySyncNetwork(ctx, reader, value, header, []string{"fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--", fetchURL, "+refs/heads/" + branch + ":refs/remotes/origin/" + branch})
	return branch, err
}

func selectRemoteBaseBranch(output string, branches []string) (string, error) {
	for _, branch := range branches {
		for line := range strings.SplitSeq(output, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && trustedOIDPattern.MatchString(fields[0]) && fields[1] == "refs/heads/"+branch {
				return branch, nil
			}
		}
	}
	return "", errors.New("remote base branch not found")
}

// 网络 Git 只读取私有、已净化的 config；连接器凭据仅进入该子进程环境。
func runRepositorySyncNetwork(ctx context.Context, reader *trustedRepositoryReader, value sessionCloneRequest, header http.Header, args []string) ([]byte, error) {
	options := []string{"-c", "protocol.http.allow=always", "-c", "protocol.https.allow=always", "-c", "http.followRedirects=false", "-c", "http.version=HTTP/1.1", "-c", "credential.helper="}
	command, err := reader.command(ctx, append(options, args...))
	if err != nil {
		return nil, err
	}
	askpass, err := createAskpass()
	if err != nil {
		return nil, err
	}
	defer func() { _ = askpass.Close(); _ = os.Remove(askpass.Name()) }()
	if runtime.GOOS == "linux" {
		command.ExtraFiles = append(command.ExtraFiles, askpass)
	}
	command.Env = cloneEnvironment(value.Username, value.Token, askpass.Name())
	if err = configureCloneProxy(command, header); err != nil {
		return nil, err
	}
	configureCloneCancellation(command)
	var output, stderr limitedRepositoryOutput
	command.Stdout, command.Stderr = &output, &stderr
	if err = command.Run(); err != nil || output.overflow || stderr.overflow {
		return nil, errors.New("remote repository synchronization failed")
	}
	return output.Bytes(), nil
}

func importSyncedRepository(ctx context.Context, reader *trustedRepositoryReader, branch string) error {
	if !api.ValidGitBranch(branch) {
		return errRepositoryReadRestricted
	}
	args := []string{"--no-pager", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", "maintenance.auto=false", "-c", "gc.auto=0", "--git-dir=" + reader.sourceCommon,
		"fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--no-prune", "--", reader.gitDirectory, "+refs/remotes/origin/" + branch + ":refs/remotes/origin/" + branch}
	command := exec.CommandContext(ctx, "/usr/bin/git")
	command.Args = append(command.Args, args...)
	command.Dir = reader.original
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ALLOW_PROTOCOL=file"}
	configureCloneCancellation(command)
	var output limitedRepositoryOutput
	command.Stdout, command.Stderr = &output, &output
	if err := command.Run(); err != nil || output.overflow {
		return errors.New("repository synchronization import failed")
	}
	return nil
}
