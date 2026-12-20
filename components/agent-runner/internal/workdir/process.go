package sandboxprovider

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Sandbox struct {
	ID         string
	TaskID     string
	TaskDir    string
	RuntimeDir string
	RootDir    string
	WorkDir    string
}

type Request struct {
	TaskID          string
	Repository      string
	BaseBranch      string
	TaskWorkspace   string
	StageWorkspaces map[string]string
	// BaseRevision is the immutable commit frozen by the control plane. When it
	// is present, providers must not resolve the mutable branch name again.
	BaseRevision string
}

type Provider interface {
	Prepare(context.Context, Request) (Sandbox, error)
	PrepareAttempt(context.Context, Sandbox, AttemptRequest) (string, error)
	Release(context.Context, Sandbox) error
}

type AttemptRequest struct {
	WorkNodeID string
	AttemptID  string
}

type AttemptPromoter interface {
	PromoteAttempt(context.Context, Sandbox, AttemptRequest, string) error
}

type PublishRequest struct {
	TaskID        string
	Title         string
	Body          string
	FinalRevision string
	BaseBranch    string
	Token         string
	Provider      string
	APIBaseURL    string
	ProxyAddress  string
	ProxyUser     string
	ProxyToken    string
}

type PublishResult struct {
	Provider string
	Branch   string
	URL      string
	Number   int
}

// TaskPublisher owns the privileged, post-execution Git push and merge-request
// side effect. Coding agents never receive the publication credential.
type TaskPublisher interface {
	Publish(context.Context, Sandbox, PublishRequest) (PublishResult, error)
}

type CodeFile struct {
	Path     string
	Size     int64
	ObjectID string
}

type CodeFileChunk struct {
	Path       string
	Revision   string
	ObjectID   string
	Size       int64
	Data       []byte
	Offset     int64
	NextOffset int64
	Done       bool
}

// CodeDiffChunk is a bounded range of a Git-native diff between a Task's
// frozen base revision and one immutable Stage attempt snapshot.
type CodeDiffChunk struct {
	BaseRevision string
	Revision     string
	Data         []byte
	Offset       int64
	NextOffset   int64
	Done         bool
}

// AttemptCodeStore freezes and serves repository files without exposing a
// caller-controlled filesystem path outside the provider boundary.
type AttemptCodeStore interface {
	SnapshotAttempt(context.Context, Sandbox, AttemptRequest, string) (string, error)
	ListAttemptCode(context.Context, string, AttemptRequest) (string, []CodeFile, error)
	ReadAttemptCode(context.Context, string, AttemptRequest, string, int64, int) (CodeFileChunk, error)
}

// TaskGitArchiveStore transfers only the immutable Git refs/objects that a
// restored Task needs. It is deliberately optional: process-only sandboxes do
// not have a repository to archive.
type TaskGitArchiveStore interface {
	ExportTaskGitBundle(context.Context, Sandbox, io.Writer) error
	ImportTaskGitBundle(context.Context, Sandbox, io.Reader) error
}

type Process struct {
	baseDir string
}

func NewProcess(baseDir string) *Process {
	return &Process{baseDir: baseDir}
}

func (p *Process) Prepare(ctx context.Context, request Request) (Sandbox, error) {
	if err := ctx.Err(); err != nil {
		return Sandbox{}, err
	}
	if p.baseDir == "" {
		return Sandbox{}, errors.New("process sandbox base directory is required")
	}
	if request.TaskID == "" {
		return Sandbox{}, errors.New("task ID is required")
	}
	if request.TaskID == "." || request.TaskID == ".." || strings.ContainsAny(request.TaskID, `/\\`) {
		return Sandbox{}, errors.New("task ID must be a single path segment")
	}
	taskDir := filepath.Join(p.baseDir, request.TaskID)
	if strings.TrimSpace(request.TaskWorkspace) != "" {
		if !filepath.IsAbs(request.TaskWorkspace) {
			return Sandbox{}, errors.New("task workspace must be absolute")
		}
		taskDir = filepath.Clean(request.TaskWorkspace)
		stagesRoot := filepath.Join(taskDir, "worknodes") + string(filepath.Separator)
		for workNodeID, workspace := range request.StageWorkspaces {
			if strings.TrimSpace(workNodeID) == "" || !filepath.IsAbs(workspace) || !strings.HasPrefix(filepath.Clean(workspace)+string(filepath.Separator), stagesRoot) {
				return Sandbox{}, errors.New("stage workspace must be an absolute path under the task worknodes directory")
			}
		}
	}
	runtimeDir := filepath.Join(taskDir, "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		return Sandbox{}, err
	}
	if err := os.MkdirAll(filepath.Join(taskDir, "repository"), 0o755); err != nil {
		return Sandbox{}, err
	}
	return Sandbox{ID: "process:" + request.TaskID, TaskID: request.TaskID, TaskDir: taskDir, RuntimeDir: runtimeDir, RootDir: runtimeDir, WorkDir: taskDir}, nil
}
