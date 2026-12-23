package project

import (
	"bytes"
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	repositoryCommandTimeout = 5 * time.Second
	repositoryRequestTimeout = 10 * time.Second
	maxRepositoryCount       = 100
	maxRepositoryWalkEntries = 10000
	maxRepositoryChanges     = 2000
	maxRepositoryBlob        = 1 << 20
	maxGitOutput             = 4 << 20
)

type sessionRepository struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
}
type sessionRepositoriesResponse struct {
	Repositories  []sessionRepository    `json:"repositories"`
	CloneProgress []sessionCloneProgress `json:"cloneProgress,omitempty"`
	Truncated     bool                   `json:"truncated"`
}
type sessionRepositoryFile struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
}
type sessionRepositoryChangesResponse struct {
	Repository sessionRepository       `json:"repository"`
	Files      []sessionRepositoryFile `json:"files"`
	Truncated  bool                    `json:"truncated"`
}
type sessionRepositoryDiffResponse struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"`
	Original  string `json:"original"`
	Modified  string `json:"modified"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
}

func repositoryQuery(request *http.Request) (string, string, bool) {
	w, c := request.URL.Query().Get("workspaceId"), request.URL.Query().Get("conversationId")
	return w, c, validSessionIdentifier(w) && validSessionIdentifier(c)
}

func (handler *sessionWorkspaceHandler) listRepositories(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), repositoryRequestTimeout)
	defer cancel()
	w, c := request.URL.Query().Get("workspaceId"), request.URL.Query().Get("conversationId")
	p := request.URL.Query().Get("projectId")
	if !validSessionIdentifier(w) || (c == "") == (p == "") || c != "" && !validSessionIdentifier(c) || p != "" && !validSessionIdentifier(p) {
		http.Error(writer, "invalid session workspace", http.StatusBadRequest)
		return
	}
	var repositories *os.Root
	var err error
	if p != "" {
		repositories, err = handler.openProjectRepositories(ctx, w, p)
	} else {
		repositories, err = handler.openScope(ctx, w, c, "repositories")
	}
	if err != nil {
		http.Error(writer, "session workspace not found", http.StatusNotFound)
		return
	}
	defer func() { _ = repositories.Close() }()
	progress, activeDirectories := handler.cloneProgress.snapshot(repositories, w, c, p)
	values, truncated, err := discoverRepositories(ctx, repositories, activeDirectories)
	if err != nil {
		http.Error(writer, "repositories unavailable", http.StatusInternalServerError)
		return
	}
	writeSessionJSON(writer, http.StatusOK, sessionRepositoriesResponse{Repositories: values, CloneProgress: progress, Truncated: truncated})
}

func (handler *sessionWorkspaceHandler) repositoryChanges(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), repositoryRequestTimeout)
	defer cancel()
	repo, reader, err := handler.requestedRepository(ctx, request)
	if err != nil {
		writeRepositoryRequestError(writer, err)
		return
	}
	defer func() { _ = reader.Close() }()
	files, truncated, err := readTrustedRepositoryChanges(ctx, reader, repo.Head)
	if err != nil {
		http.Error(writer, "repository unavailable", http.StatusInternalServerError)
		return
	}
	writeSessionJSON(writer, http.StatusOK, sessionRepositoryChangesResponse{Repository: repo, Files: files, Truncated: truncated})
}

func (handler *sessionWorkspaceHandler) repositoryDiff(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), repositoryRequestTimeout)
	defer cancel()
	repo, reader, err := handler.requestedRepository(ctx, request)
	if err != nil {
		writeRepositoryRequestError(writer, err)
		return
	}
	defer func() { _ = reader.Close() }()
	filePath := request.URL.Query().Get("path")
	if !validSessionFilePath(filePath) {
		http.Error(writer, "invalid repository path", http.StatusBadRequest)
		return
	}
	files, _, err := readTrustedRepositoryChanges(ctx, reader, repo.Head)
	if err != nil {
		http.Error(writer, "repository unavailable", http.StatusInternalServerError)
		return
	}
	var changed *sessionRepositoryFile
	for index := range files {
		if files[index].Path == filePath {
			changed = &files[index]
			break
		}
	}
	if changed == nil {
		http.Error(writer, "repository change not found", http.StatusNotFound)
		return
	}
	result, err := readTrustedRepositoryDiff(ctx, reader, repo.Head, *changed)
	if err != nil {
		http.Error(writer, "repository change unavailable", http.StatusInternalServerError)
		return
	}
	writeSessionJSON(writer, http.StatusOK, result)
}

var errInvalidRepositoryRequest = errors.New("invalid repository request")
var errRepositoryNotFound = errors.New("repository not found")

func writeRepositoryRequestError(writer http.ResponseWriter, err error) {
	if errors.Is(err, errInvalidRepositoryRequest) {
		http.Error(writer, "invalid repository", http.StatusBadRequest)
	} else {
		http.Error(writer, "repository not found", http.StatusNotFound)
	}
}

func (handler *sessionWorkspaceHandler) requestedRepository(ctx context.Context, request *http.Request) (sessionRepository, *trustedRepositoryReader, error) {
	w, c, ok := repositoryQuery(request)
	name := request.URL.Query().Get("repository")
	if !ok || !validSessionFilePath(name) {
		return sessionRepository{}, nil, errInvalidRepositoryRequest
	}
	repositories, err := handler.openScope(ctx, w, c, "repositories")
	if err != nil {
		return sessionRepository{}, nil, errRepositoryNotFound
	}
	defer func() { _ = repositories.Close() }()
	root, err := safefs.ScopeRoot(repositories, name)
	if err != nil {
		return sessionRepository{}, nil, errRepositoryNotFound
	}
	defer func() { _ = root.Close() }()
	reader, err := newTrustedRepositoryReader(ctx, root.Name(), root.Name())
	if err != nil {
		return sessionRepository{}, nil, errRepositoryNotFound
	}
	value := describeTrustedRepository(ctx, reader, name)
	return value, reader, nil
}

// vanishedGitMetadata accepts an entry that was removed during the walk.
// Other git processes create and remove lock files while the walk runs. For
// example, git commit starts a detached auto maintenance that holds
// objects/maintenance.lock after the commit returns. A removed entry is safe.
func vanishedGitMetadata(name string, err error) error {
	if name != "." && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func checkGitMetadataEntry(entry fs.DirEntry) error {
	if entry.Type()&os.ModeSymlink != 0 {
		return errors.New("git metadata symlink")
	}
	info, err := entry.Info()
	if err != nil {
		return vanishedGitMetadata(entry.Name(), err)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return errors.New("unsupported git metadata type")
	}
	return nil
}

func pathWithin(boundary, candidate string) bool {
	b, err1 := filepath.EvalSymlinks(boundary)
	c, err2 := filepath.EvalSymlinks(candidate)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(b, c)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type limitedRepositoryOutput struct {
	bytes.Buffer
	overflow bool
}

func (output *limitedRepositoryOutput) Write(value []byte) (int, error) {
	n := len(value)
	remaining := maxGitOutput - output.Len()
	if remaining > 0 {
		if len(value) > remaining {
			output.Buffer.Write(value[:remaining])
		} else {
			output.Buffer.Write(value)
		}
	}
	if len(value) > remaining {
		output.overflow = true
		return n, errors.New("git output too large")
	}
	return n, nil
}
func (output *limitedRepositoryOutput) Bytes() []byte { return output.Buffer.Bytes() }

type truncatingRepositoryOutput struct {
	bytes.Buffer
	truncated bool
}

func (output *truncatingRepositoryOutput) Write(value []byte) (int, error) {
	n := len(value)
	remaining := maxRepositoryBlob + 1 - output.Len()
	if remaining > 0 {
		if len(value) > remaining {
			output.Buffer.Write(value[:remaining])
		} else {
			output.Buffer.Write(value)
		}
	}
	if len(value) > remaining {
		output.truncated = true
	}
	return n, nil
}

func readRepositoryBlob(ctx context.Context, reader *trustedRepositoryReader, head, name string) ([]byte, bool, error) {
	return reader.ReadBlob(ctx, head, name)
}

func workingFileMatchesHead(ctx context.Context, directory, head, name string, reader *trustedRepositoryReader) (bool, error) {
	if head == "" {
		return false, nil
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return false, err
	}
	defer func() { _ = root.Close() }()
	working, _, err := readRepositoryFile(root, name)
	if err != nil {
		return false, err
	}
	original, truncated, err := readRepositoryBlob(ctx, reader, head, name)
	if err != nil {
		return false, err
	}
	return !truncated && len(working) <= maxRepositoryBlob && bytes.Equal(original, working), nil
}

func rawRepositoryStatus(code string) string {
	if code == "U" {
		return "conflicted"
	}
	if strings.HasPrefix(code, "R") || strings.HasPrefix(code, "C") {
		return "renamed"
	}
	switch code {
	case "A":
		return "added"
	case "D":
		return "deleted"
	case "T":
		return "typechanged"
	}
	return "modified"
}

func conflictHasBase(ctx context.Context, reader *trustedRepositoryReader, name string) (bool, error) {
	output, err := reader.Run(ctx, "ls-files", "--stage", "-z", "--", name)
	if err != nil {
		return false, err
	}
	for _, record := range bytes.Split(output, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		tab := bytes.IndexByte(record, '\t')
		if tab < 0 {
			return false, errors.New("invalid conflict entry")
		}
		metadata := bytes.Fields(record[:tab])
		if len(metadata) != 3 {
			return false, errors.New("invalid conflict metadata")
		}
		if string(metadata[2]) == "1" {
			return true, nil
		}
	}
	return false, nil
}

func readRepositoryFile(root *os.Root, name string) ([]byte, fs.FileInfo, error) {
	safe, err := safefs.OpenRoot(root)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = safe.Close() }()
	file, err := safe.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = file.Close() }()
	openedInfo, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !openedInfo.Mode().IsRegular() {
		return nil, openedInfo, nil
	}
	content, err := io.ReadAll(io.LimitReader(file, maxRepositoryBlob+1))
	return content, openedInfo, err
}

func repositoryText(content []byte) (string, bool, bool) {
	truncated := len(content) > maxRepositoryBlob
	if truncated {
		content = content[:maxRepositoryBlob]
	}
	binary := bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content)
	if binary {
		return "", true, truncated
	}
	return string(content), false, truncated
}
