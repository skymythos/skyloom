package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/google/uuid"
)

const (
	RepositoryCloneQueued      = "queued"
	RepositoryCloneRunning     = "running"
	RepositoryCloneSucceeded   = "succeeded"
	RepositoryCloneFailed      = "failed"
	RepositoryCloneInterrupted = "interrupted"
)

type RepositoryCloneStartRequest struct {
	conversationworkspace.RepositoryCloneRequest
	RequestID string `json:"requestId"`
}

type RepositoryCloneJob struct {
	ID         string                     `json:"id"`
	Path       string                     `json:"path"`
	State      string                     `json:"state"`
	ErrorCode  string                     `json:"errorCode,omitempty"`
	CreatedAt  time.Time                  `json:"createdAt"`
	UpdatedAt  time.Time                  `json:"updatedAt"`
	RetryInput *RepositoryCloneRetryInput `json:"retryInput,omitempty"`
}

// RepositoryCloneRetryInput 是项目克隆的可编辑原输入，不包含运行时授权凭据。
// 新尝试必须由调用方生成新 requestId；回填字段不修改已完成任务。
type RepositoryCloneRetryInput struct {
	URL         string `json:"url"`
	Directory   string `json:"directory"`
	Branch      string `json:"branch,omitempty"`
	ConnectorID string `json:"connectorId,omitempty"`
}

type repositoryCloneRecord struct {
	RepositoryCloneJob
	WorkspaceID, ConversationID, ProjectID, MachineID, UserID string
	RequestID, RequestSHA256                                  string
	URL, Branch, Directory, ConnectorID                       string
	BudgetTotal                                               string
	DestinationKey, LeaseOwner                                string
	LeaseUntil                                                *time.Time
}

// RepositoryCloneJobRepository is optional so repositories used by focused
// Workspace Agent tests do not need to implement the clone queue.
type RepositoryCloneJobRepository interface {
	CreateRepositoryClone(context.Context, repositoryCloneRecord, int) (repositoryCloneRecord, error)
	ListRepositoryClones(context.Context, string, string, string) ([]repositoryCloneRecord, error)
	ListProjectRepositoryClones(context.Context, string, string, string, string) ([]repositoryCloneRecord, error)
	ClaimRepositoryClone(context.Context, string, time.Duration, time.Time) (repositoryCloneRecord, error)
	CompleteRepositoryClone(context.Context, string, string, string, string, string, time.Time) error
	InterruptExpiredRepositoryClones(context.Context, time.Time) error
}

type RepositoryClonePrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
}

func (a *Application) SetRepositoryCloneJobs(repository RepositoryCloneJobRepository) error {
	if a == nil || repository == nil {
		return ErrInvalid
	}
	a.repositoryCloneJobs = repository
	return nil
}

func (a *Application) StartConversationRepositoryClone(ctx context.Context, principal identity.Principal, request RepositoryCloneStartRequest) (RepositoryCloneJob, error) {
	return a.startConversationRepositoryClone(ctx, principal, request, 2)
}

// 创建会话时允许一次录入至多 20 个仓库；执行并发仍由 Clone worker 的原预算限制。
func (a *Application) startConversationRepositoryClone(ctx context.Context, principal identity.Principal, request RepositoryCloneStartRequest, activeLimit int) (RepositoryCloneJob, error) {
	if a == nil || a.repositoryCloneJobs == nil {
		return RepositoryCloneJob{}, conversationworkspace.ErrUnavailable
	}
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	request.RequestID = strings.TrimSpace(request.RequestID)
	destination, validationErr := conversationworkspace.RepositoryCloneDirectory(request.RepositoryCloneRequest)
	if request.RequestID == "" || len(request.RequestID) > 128 || strings.ContainsAny(request.RequestID, "\x00\r\n") || validationErr != nil {
		return RepositoryCloneJob{}, ErrInvalid
	}
	detail, err := a.GetConversation(ctx, principal, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return RepositoryCloneJob{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession || detail.Conversation.ProjectID != "" || detail.Conversation.ThreadID != "" {
		return RepositoryCloneJob{}, ErrCapabilityUnavailable
	}
	budget, err := a.resolveCloneBudget(ctx, principal, "")
	if err != nil {
		return RepositoryCloneJob{}, err
	}
	digest := repositoryCloneDigest(request)
	now := time.Now().UTC()
	record, err := a.repositoryCloneJobs.CreateRepositoryClone(ctx, repositoryCloneRecord{
		RepositoryCloneJob: RepositoryCloneJob{ID: uuid.NewString(), Path: "repositories/" + destination, State: RepositoryCloneQueued, CreatedAt: now, UpdatedAt: now},
		WorkspaceID:        request.WorkspaceID, ConversationID: request.ConversationID, UserID: principal.SubjectID,
		RequestID: request.RequestID, RequestSHA256: digest, URL: request.URL, Branch: request.Branch,
		Directory: request.Directory, ConnectorID: request.ConnectorID, DestinationKey: destination, BudgetTotal: budget.Total.String(),
	}, activeLimit)
	if err != nil {
		return RepositoryCloneJob{}, err
	}
	return repositoryCloneJob(record), nil
}

func (a *Application) ListConversationRepositoryClones(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) ([]RepositoryCloneJob, error) {
	if a == nil || a.repositoryCloneJobs == nil {
		return nil, conversationworkspace.ErrUnavailable
	}
	workspaceID, conversationID = strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	detail, err := a.GetConversation(ctx, principal, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession {
		return nil, ErrCapabilityUnavailable
	}
	records, err := a.repositoryCloneJobs.ListRepositoryClones(ctx, principal.SubjectID, workspaceID, conversationID)
	if err != nil {
		return nil, err
	}
	jobs := make([]RepositoryCloneJob, len(records))
	for i := range records {
		jobs[i] = repositoryCloneJob(records[i])
	}
	return jobs, nil
}

func repositoryCloneDigest(request RepositoryCloneStartRequest) string {
	parts := []string{request.WorkspaceID, request.ConversationID, request.URL, request.Branch, request.Directory, request.ConnectorID}
	if request.ProjectID != "" {
		parts = []string{request.WorkspaceID, request.ProjectID, request.URL, request.Branch, request.Directory, request.ConnectorID}
	}
	value := strings.Join(parts, "\x00")
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

type RepositoryCloneWorkerConfig struct {
	Repository                      RepositoryCloneJobRepository
	Application                     *Application
	Principals                      RepositoryClonePrincipalResolver
	WorkerID                        string
	PollInterval, LeaseTTL, Timeout time.Duration
	Concurrency                     int
}

type RepositoryCloneWorker struct {
	config RepositoryCloneWorkerConfig
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

func NewRepositoryCloneWorker(config RepositoryCloneWorkerConfig) (*RepositoryCloneWorker, error) {
	config.WorkerID = strings.TrimSpace(config.WorkerID)
	if config.Repository == nil || config.Application == nil || config.Principals == nil || config.WorkerID == "" {
		return nil, ErrInvalid
	}
	if config.PollInterval <= 0 {
		config.PollInterval = 500 * time.Millisecond
	}
	budget, err := clonebudget.LoadBudget()
	if err != nil {
		return nil, err
	}
	if config.Timeout <= 0 {
		config.Timeout = budget.JobTimeout()
	}
	if config.Timeout > budget.JobTimeout() {
		return nil, ErrInvalid
	}
	if config.LeaseTTL <= config.Timeout {
		config.LeaseTTL = config.Timeout + 15*time.Second
	}
	if config.Concurrency == 0 {
		config.Concurrency = 2
	}
	if config.Concurrency < 1 || config.Concurrency > 2 {
		return nil, ErrInvalid
	}
	return &RepositoryCloneWorker{config: config, done: make(chan struct{})}, nil
}

func (w *RepositoryCloneWorker) Start(parent context.Context) {
	w.once.Do(func() {
		ctx, cancel := context.WithCancel(parent)
		w.cancel = cancel
		go safego.Run("repository-clone-supervisor", func() {
			defer close(w.done)
			var workers sync.WaitGroup
			for i := 0; i < w.config.Concurrency; i++ {
				safego.Go(&workers, "repository-clone-worker", func() { w.run(ctx) })
			}
			workers.Wait()
		})
	})
}

func (w *RepositoryCloneWorker) Close() {
	if w.cancel != nil {
		w.cancel()
		<-w.done
	}
}

func (w *RepositoryCloneWorker) run(ctx context.Context) {
	backoff := pollbackoff.NewIdle(w.config.PollInterval)
	for {
		processed, _ := w.ProcessOne(ctx)
		if processed {
			backoff.Reset()
			continue
		}
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
	}
}

func (w *RepositoryCloneWorker) ProcessOne(ctx context.Context) (bool, error) {
	now := time.Now().UTC()
	if err := w.config.Repository.InterruptExpiredRepositoryClones(ctx, now); err != nil {
		return false, err
	}
	record, err := w.config.Repository.ClaimRepositoryClone(ctx, w.config.WorkerID, w.config.LeaseTTL, now)
	if errors.Is(err, ErrJobUnavailable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	runtimeCtx, cancel := context.WithTimeout(ctx, w.config.Timeout)
	defer cancel()
	principal, runErr := w.config.Principals.ResolveActivePrincipal(runtimeCtx, record.UserID)
	result := conversationworkspace.RepositoryCloneResult{}
	if runErr == nil {
		if record.ProjectID != "" {
			runtimeCtx = executionenvironment.WithMachine(runtimeCtx, record.MachineID)
		}
		request := conversationworkspace.RepositoryCloneRequest{ProgressID: record.ID, WorkspaceID: record.WorkspaceID, ConversationID: record.ConversationID, ProjectID: record.ProjectID, URL: record.URL, Branch: record.Branch, Directory: record.Directory, ConnectorID: record.ConnectorID}
		if record.ProjectID != "" {
			result, runErr = w.config.Application.CloneProjectRepository(runtimeCtx, principal, request)
		} else {
			result, runErr = w.config.Application.CloneConversationRepository(runtimeCtx, principal, request)
		}
	}
	state, code, resultPath := RepositoryCloneSucceeded, "", record.Path
	if runErr != nil {
		state = RepositoryCloneFailed
		code = repositoryCloneErrorCode(runErr)
	} else if result.Path != record.Path {
		state, code = RepositoryCloneFailed, "chat.repository_clone_failed"
	}
	if ctx.Err() != nil {
		state, code = RepositoryCloneInterrupted, "chat.repository_clone_interrupted"
	}
	completionCtx, cancelCompletion := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelCompletion()
	return true, w.config.Repository.CompleteRepositoryClone(completionCtx, record.ID, w.config.WorkerID, state, resultPath, code, time.Now().UTC())
}

func repositoryCloneErrorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, conversationworkspace.ErrCloneTimeout):
		return "chat.repository_clone_timeout"
	case errors.Is(err, conversationworkspace.ErrCloneAuthentication):
		return "chat.repository_clone_authentication"
	case errors.Is(err, conversationworkspace.ErrCloneExisting):
		return "chat.repository_clone_existing"
	case errors.Is(err, conversationworkspace.ErrCloneHostKey):
		return "chat.repository_clone_host_key"
	case errors.Is(err, conversationworkspace.ErrCloneNetwork):
		return "chat.repository_clone_network"
	case errors.Is(err, conversationworkspace.ErrCloneRuntimeUpgradeRequired):
		return "chat.repository_clone_runtime_upgrade_required"
	case errors.Is(err, ErrForbidden), errors.Is(err, identity.ErrAuthenticationFailed), errors.Is(err, conversationworkspace.ErrForbidden):
		return "chat.session_files_forbidden"
	case errors.Is(err, ErrNotFound), errors.Is(err, conversationworkspace.ErrNotFound):
		return "chat.session_files_not_found"
	case errors.Is(err, ErrCapabilityUnavailable):
		return "chat.session_files_not_supported"
	case errors.Is(err, conversationworkspace.ErrUnavailable):
		return "chat.session_files_unavailable"
	case errors.Is(err, ErrInvalid), errors.Is(err, conversationworkspace.ErrInvalid):
		return "chat.repository_clone_invalid"
	default:
		return "chat.repository_clone_failed"
	}
}
