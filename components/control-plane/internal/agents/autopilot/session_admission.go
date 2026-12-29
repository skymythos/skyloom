package autopilot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type sessionCommand struct {
	workspace string
	key       string
	digest    string
}

type sessionAdmission struct {
	cmd   sessionCommand
	sess  Session
	spec  managed.RunSpec
	first *SessionEvent
}

func makeSessionCommand(workspace, agent, actor string, input CreateSessionInput) (sessionCommand, error) {
	if input.IdempotencyKey == "" {
		return sessionCommand{}, nil
	}
	if strings.TrimSpace(actor) == "" || strings.TrimSpace(input.IdempotencyKey) == "" || utf8.RuneCountInString(input.IdempotencyKey) > 200 {
		return sessionCommand{}, ErrInvalid
	}
	key := sha256.Sum256(mustJSON([]string{workspace, agent, actor, defaultChannelName(input.Channel), input.IdempotencyKey}))
	input.IdempotencyKey = ""
	input.Channel = defaultChannelName(input.Channel)
	digest := sha256.Sum256(mustJSON(input))
	return sessionCommand{workspace: workspace, key: hex.EncodeToString(key[:]), digest: hex.EncodeToString(digest[:])}, nil
}

type transactionalOrchestrator interface {
	SubmitReservedSession(context.Context, managed.RunSpec, *pgxpool.Pool, func(pgx.Tx) error) (managed.RunRecord, error)
}

func (s PostgresStore) findAdmission(ctx context.Context, cmd sessionCommand) (Session, error) {
	var digest string
	var raw []byte
	err := s.query.QueryRow(ctx, "SELECT intent_digest,body FROM autopilot_sessions WHERE workspace_id=$1 AND create_key=$2", cmd.workspace, cmd.key).Scan(&digest, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if digest != cmd.digest {
		return Session{}, ErrConflict
	}
	var sess Session
	if err := json.Unmarshal(raw, &sess); err != nil {
		return Session{}, err
	}
	return sess, nil
}

func (s PostgresStore) admitSession(ctx context.Context, orch SessionOrchestrator, a sessionAdmission) (Session, error) {
	atomic, ok := orch.(transactionalOrchestrator)
	if !ok {
		return Session{}, ErrUnavailable
	}
	_, err := atomic.SubmitReservedSession(ctx, a.spec, s.pool, func(tx pgx.Tx) error {
		bound := PostgresStore{query: tx}
		if err := bound.lockAgentAndCheckBinding(ctx, a.sess.WorkspaceID, a.sess.AgentID, a.sess.AgentVersion); err != nil {
			return err
		}
		if _, err := bound.insertSession(ctx, a.sess, a.cmd); err != nil {
			return err
		}
		if a.first != nil {
			_, err := bound.AppendEvent(ctx, a.sess.WorkspaceID, *a.first)
			return err
		}
		return nil
	})
	if err != nil {
		return Session{}, err
	}
	return a.sess, nil
}

type memoryAdmission struct {
	ready   chan struct{}
	digest  string
	receipt Session
	err     error
}

func (s *MemoryStore) findAdmission(ctx context.Context, cmd sessionCommand) (Session, error) {
	s.mu.Lock()
	entry := s.admissions[cmd.key]
	s.mu.Unlock()
	if entry == nil {
		return Session{}, ErrNotFound
	}
	if entry.digest != cmd.digest {
		return Session{}, ErrConflict
	}
	select {
	case <-ctx.Done():
		return Session{}, ctx.Err()
	case <-entry.ready:
		return cloneSession(entry.receipt), entry.err
	}
}

func (s *MemoryStore) admitSession(ctx context.Context, orch SessionOrchestrator, a sessionAdmission) (Session, error) {
	s.mu.Lock()
	id := scopedKey(a.sess.WorkspaceID, a.sess.ID)
	agentKey := scopedKey(a.sess.WorkspaceID, a.sess.AgentID)
	if err := s.checkMemorySessionBinding(a.sess, agentKey); err != nil {
		s.mu.Unlock()
		return Session{}, err
	}
	if _, exists := s.sessions[id]; exists || (a.cmd.key != "" && s.admissions[a.cmd.key] != nil) {
		s.mu.Unlock()
		return Session{}, ErrConflict
	}
	var entry *memoryAdmission
	if a.cmd.key != "" {
		entry = &memoryAdmission{ready: make(chan struct{}), digest: a.cmd.digest}
		s.admissions[a.cmd.key] = entry
	}
	s.pendingSessions[agentKey]++
	s.mu.Unlock()
	rec, err := orch.SubmitSession(ctx, a.spec)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finishPendingSession(agentKey)
	var result Session
	if err == nil {
		result = projectSessionFromRun(a.sess, rec)
		s.sessions[id] = cloneSession(result)
		if a.first != nil {
			a.first.Seq = 1
			s.events[id] = []SessionEvent{*a.first}
		}
	}
	if entry != nil {
		if err != nil {
			delete(s.admissions, a.cmd.key)
		}
		entry.receipt = cloneSession(result)
		entry.err = mapManagedSessionErr(err)
		close(entry.ready)
	}
	return result, err
}

func (s *MemoryStore) finishPendingSession(agentKey string) {
	s.pendingSessions[agentKey]--
	if s.pendingSessions[agentKey] == 0 {
		delete(s.pendingSessions, agentKey)
	}
}

func (s *MemoryStore) checkMemorySessionBinding(sess Session, agentKey string) error {
	if agent, exists := s.agents[agentKey]; !exists || agent.deletedAt != nil {
		return ErrNotFound
	}
	state := s.availability[releaseKey{sess.WorkspaceID, sess.AgentID, sess.AgentVersion}]
	if state == ReleaseRevoked || state == ReleaseDraining {
		return ErrReleaseUnavailable
	}
	return nil
}

// CreateSession launches a stateful DomainSession run against a published Managed Agent version.
func (s *Service) CreateSession(ctx context.Context, workspaceID, agentRef, actorID string, input CreateSessionInput) (Session, error) {
	if s == nil || s.Store == nil || s.Orch == nil {
		return Session{}, ErrUnavailable
	}
	agent, err := s.ResolvePublishedAgent(ctx, workspaceID, agentRef)
	if err != nil {
		return Session{}, err
	}
	firedTriggerID := strings.TrimSpace(input.TriggerID)
	if firedTriggerID != "" {
		ctx, input, err = applySessionTriggerInput(ctx, agent, input)
		if err != nil {
			return Session{}, err
		}
	}
	agent = refreshPureEmployeeAgentBeforeSession(ctx, s, workspaceID, actorID, agent)
	cmd, err := makeSessionCommand(workspaceID, agent.ID, actorID, input)
	if err != nil {
		return Session{}, err
	}
	if cmd.key != "" {
		receipt, err := s.Store.findAdmission(ctx, cmd)
		if !errors.Is(err, ErrNotFound) {
			return receipt, err
		}
	}
	ver, imageDigest, spec, err := s.prepareSessionLaunch(ctx, workspaceID, agent, actorID, input)
	if err != nil {
		return Session{}, err
	}
	now := s.now()
	sess := Session{
		ID: spec.WorkspaceScope.UserID, WorkspaceID: workspaceID, AgentID: agent.ID, AgentName: agent.Name, AgentSlug: agent.Slug,
		AgentVersion: ver.Version, ManagedRunID: spec.RunID,
		Summary:       summarizeSessionMessage(input.InitialMessage),
		Model:         strings.TrimSpace(ver.Snapshot.Model),
		EnvironmentID: strings.TrimSpace(ver.Snapshot.EnvironmentID), ImageDigest: imageDigest,
		Channel: defaultChannelName(input.Channel), CallerID: strings.TrimSpace(input.CallerID), ScopeKey: strings.TrimSpace(input.ScopeKey),
		Status: string(managed.StateQueued), CreatedBy: actorID, CreatedAt: now, UpdatedAt: now,
	}
	admission := sessionAdmission{cmd: cmd, sess: sess, spec: spec}
	if strings.TrimSpace(input.InitialMessage) != "" {
		admission.first = &SessionEvent{
			ID: newID("evt"), SessionID: sess.ID, Kind: "user.message", ActorID: actorID,
			Payload: mustJSON(map[string]string{"text": input.InitialMessage}), CreatedAt: now,
		}
	}
	created, err := s.commitAdmission(ctx, admission)
	if err == nil && firedTriggerID != "" {
		recordTriggerFire(ctx, s, workspaceID, agent.ID, firedTriggerID, created.ID, now)
	}
	return created, err
}

func (s *Service) EvaluateDueWorkspaceTriggers(ctx context.Context, workspaceID string, now time.Time) ([]Session, error) {
	return evaluateDueWorkspaceTriggers(ctx, s, workspaceID, now)
}

func (s *Service) EvaluateAllDueTriggers(ctx context.Context, now time.Time) ([]Session, error) {
	return evaluateAllDueTriggers(ctx, s, now)
}

func (s *Service) RunTriggerScheduler(ctx context.Context) {
	runTriggerScheduler(ctx, s)
}

func (s *Service) commitAdmission(ctx context.Context, admission sessionAdmission) (Session, error) {
	cmd := admission.cmd
	created, err := s.Store.admitSession(ctx, s.Orch, admission)
	if errors.Is(err, ErrConflict) && cmd.key != "" {
		if original, lookupErr := s.Store.findAdmission(ctx, cmd); !errors.Is(lookupErr, ErrNotFound) {
			return original, lookupErr
		}
	}
	return created, mapManagedSessionErr(err)
}
