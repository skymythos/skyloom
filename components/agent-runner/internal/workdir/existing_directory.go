package sandboxprovider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ExistingDirectory runs a managed WorkNode in an already-authorized
// Conversation workspace. The provider never accepts a caller-selected root:
// allowedRoot is fixed when the private Development Environment handler is
// constructed and TaskWorkspace must be exactly that root.
type ExistingDirectory struct{ allowedRoot string }

func NewExistingDirectory(allowedRoot string) (*ExistingDirectory, error) {
	if !filepath.IsAbs(allowedRoot) || filepath.Clean(allowedRoot) == string(filepath.Separator) {
		return nil, errors.New("existing workspace root must be a specific absolute path")
	}
	return &ExistingDirectory{allowedRoot: filepath.Clean(allowedRoot)}, nil
}

func (p *ExistingDirectory) Prepare(ctx context.Context, request Request) (Sandbox, error) {
	if err := ctx.Err(); err != nil {
		return Sandbox{}, err
	}
	if p == nil || request.TaskID == "" || request.TaskID == "." || request.TaskID == ".." || strings.ContainsAny(request.TaskID, `/\\`) || filepath.Clean(request.TaskWorkspace) != p.allowedRoot {
		return Sandbox{}, errors.New("existing Conversation workspace request is invalid")
	}
	info, err := os.Stat(p.allowedRoot)
	if err != nil || !info.IsDir() {
		return Sandbox{}, errors.New("existing Conversation workspace is unavailable")
	}
	runtimeDir := filepath.Join(p.allowedRoot, ".fusion", "managed-executions", request.TaskID)
	if err = os.MkdirAll(runtimeDir, 0o700); err != nil {
		return Sandbox{}, err
	}
	for workNodeID, workspace := range request.StageWorkspaces {
		if workNodeID == "" || filepath.Clean(workspace) != p.allowedRoot {
			return Sandbox{}, errors.New("managed WorkNode must use its Conversation workspace")
		}
	}
	return Sandbox{ID: "conversation:" + request.TaskID, TaskID: request.TaskID, TaskDir: p.allowedRoot, RuntimeDir: runtimeDir, RootDir: runtimeDir, WorkDir: p.allowedRoot}, nil
}

func (p *ExistingDirectory) PrepareAttempt(ctx context.Context, sandbox Sandbox, request AttemptRequest) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if p == nil || filepath.Clean(sandbox.TaskDir) != p.allowedRoot || request.WorkNodeID == "" || request.AttemptID == "" {
		return "", errors.New("managed WorkNode attempt is invalid")
	}
	return p.allowedRoot, nil
}
