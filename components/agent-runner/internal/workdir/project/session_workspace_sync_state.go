package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type repositorySyncRecord struct {
	repositorySyncResult
	RemoteURL string `json:"remoteUrl"`
}

func repositorySyncPath(workspace, project, directory string) string {
	sum := sha256.Sum256([]byte(directory))
	return filepath.Join(".fusion", "repository-bases", workspace, project, hex.EncodeToString(sum[:])+".json")
}

func saveRepositorySync(root string, request sessionCloneRequest, result repositorySyncResult) error {
	state, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = state.Close() }()
	name := repositorySyncPath(request.WorkspaceID, request.ProjectID, request.Directory)
	if err = secureProjectPath(state, filepath.Dir(name), true); err != nil {
		return err
	}
	scope, err := state.OpenRoot(filepath.Dir(name))
	if err != nil {
		return err
	}
	defer func() { _ = scope.Close() }()
	content, err := json.Marshal(repositorySyncRecord{repositorySyncResult: result, RemoteURL: request.URL})
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(scope.Name(), ".base-")
	if err != nil {
		return err
	}
	temporaryName := filepath.Base(temporary.Name())
	defer func() { _ = scope.Remove(temporaryName) }()
	_, writeErr := temporary.Write(content)
	closeErr := temporary.Close()
	if err = errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return scope.Rename(temporaryName, filepath.Base(name))
}

func (w *ThreadWorkspace) syncedRepositoryBase(thread api.Thread, repo api.ThreadRepository) (repositorySyncRecord, error) {
	var record repositorySyncRecord
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return record, err
	}
	defer func() { _ = root.Close() }()
	name := repositorySyncPath(thread.WorkspaceID, thread.ProjectID, repo.Path)
	if err = secureProjectPath(root, filepath.Dir(name), false); err != nil {
		return record, err
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<10 {
		return record, errRepositoryReadConflict
	}
	content, err := root.ReadFile(name)
	if err != nil {
		return record, err
	}
	if json.Unmarshal(content, &record) != nil || !validRepositorySyncRecord(record, repo) {
		return record, errRepositoryReadConflict
	}
	return record, nil
}

func validRepositorySyncRecord(record repositorySyncRecord, repo api.ThreadRepository) bool {
	return record.RemoteURL == repo.RemoteURL && record.Path == "repositories/"+repo.Path &&
		api.ValidGitBranch(record.Branch) && trustedOIDPattern.MatchString(record.Head)
}
