package collaboration

import (
	"context"
	"errors"
	"sync"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// ActivePrincipalResolver reconstructs authorization for durable background
// work without creating or extending a browser session.
type ActivePrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
}

type ManagedSessionReconcilerConfig struct {
	Service     *Service
	Repository  WorkingManagedSessionRepository
	Principals  ActivePrincipalResolver
	BatchSize   int
	Concurrency int
}

// ManagedSessionReconciler advances only durable Fusion-managed executions.
// It never reads through List and never substitutes a later Turn for the one
// that originally started the invocation.
type ManagedSessionReconciler struct {
	service     *Service
	repository  WorkingManagedSessionRepository
	principals  ActivePrincipalResolver
	batchSize   int
	concurrency int
	mu          sync.Mutex
	afterID     string
}

func NewManagedSessionReconciler(config ManagedSessionReconcilerConfig) (*ManagedSessionReconciler, error) {
	if config.Service == nil || config.Repository == nil || config.Principals == nil {
		return nil, ErrInvalid
	}
	if config.BatchSize <= 0 {
		config.BatchSize = 32
	}
	if config.Concurrency <= 0 {
		config.Concurrency = 4
	}
	return &ManagedSessionReconciler{service: config.Service, repository: config.Repository, principals: config.Principals, batchSize: config.BatchSize, concurrency: config.Concurrency}, nil
}

func (r *ManagedSessionReconciler) Reconcile(ctx context.Context) error {
	if r == nil || r.service == nil || r.repository == nil || r.principals == nil {
		return ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	sessions, err := r.repository.ListWorkingManagedSessions(ctx, r.afterID, r.batchSize)
	if err != nil {
		return err
	}
	if len(sessions) == 0 && r.afterID != "" {
		// One bounded wrap gives sessions below the immutable cursor their turn.
		r.afterID = ""
		sessions, err = r.repository.ListWorkingManagedSessions(ctx, r.afterID, r.batchSize)
		if err != nil {
			return err
		}
	}
	if len(sessions) != 0 {
		r.afterID = sessions[len(sessions)-1].ID
	}
	var (
		workers sync.WaitGroup
		mu      sync.Mutex
		errs    []error
		limit   = make(chan struct{}, r.concurrency)
	)
	for _, session := range sessions {
		session := session
		limit <- struct{}{}
		safego.Go(&workers, "collaboration.reconcile_session", func() {
			defer func() { <-limit }()
			principal, resolveErr := r.principals.ResolveActivePrincipal(ctx, session.UserID)
			if resolveErr == nil {
				_, resolveErr = r.service.Poll(ctx, principal, InvocationRequest{InvocationID: session.LastInvocationID, SessionID: session.ID, WorkspaceID: session.WorkspaceID, ConversationID: session.ConversationID, TurnID: session.LastInvocationTurnID})
			}
			if resolveErr != nil && !errors.Is(resolveErr, ErrConflict) {
				mu.Lock()
				errs = append(errs, resolveErr)
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	return errors.Join(errs...)
}
