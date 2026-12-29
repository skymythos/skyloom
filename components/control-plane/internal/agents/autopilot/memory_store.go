package autopilot

import (
	"context"
	"maps"
	"sort"
	"sync"
	"time"
)

type memoryAgentEntry struct {
	agent     ManagedAgent
	deletedAt *time.Time
}

// MemoryStore is an in-memory Store implementation for fast deterministic testing.
type MemoryStore struct {
	mu              sync.Mutex
	agents          map[string]memoryAgentEntry
	versions        map[string][]ManagedAgentVersion
	publications    map[string]memoryPublication
	availability    map[releaseKey]ReleaseAvailability
	sessions        map[string]Session
	admissions      map[string]*memoryAdmission
	pendingSessions map[string]int
	events          map[string][]SessionEvent
	imConns         map[string]IMConnection
	imLeases        map[string]memoryIMLease
	imDedup         map[string]time.Time
	imRoutes        map[string]IMRoute
}

// NewMemoryStore initializes an empty thread-safe MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		agents:          make(map[string]memoryAgentEntry),
		versions:        make(map[string][]ManagedAgentVersion),
		publications:    make(map[string]memoryPublication),
		availability:    make(map[releaseKey]ReleaseAvailability),
		sessions:        make(map[string]Session),
		admissions:      make(map[string]*memoryAdmission),
		pendingSessions: make(map[string]int),
		events:          make(map[string][]SessionEvent),
		imConns:         make(map[string]IMConnection),
		imLeases:        make(map[string]memoryIMLease),
		imDedup:         make(map[string]time.Time),
		imRoutes:        make(map[string]IMRoute),
	}
}

func scopedKey(workspaceID, id string) string { return workspaceID + "\x00" + id }

func (s *MemoryStore) ListAgents(ctx context.Context, workspaceID string) ([]ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ManagedAgent, 0)
	for _, entry := range s.agents {
		if entry.agent.WorkspaceID == workspaceID && entry.deletedAt == nil {
			out = append(out, cloneManagedAgent(entry.agent))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *MemoryStore) ListAllAgents(ctx context.Context) ([]ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ManagedAgent, 0, len(s.agents))
	for _, entry := range s.agents {
		if entry.deletedAt == nil {
			out = append(out, cloneManagedAgent(entry.agent))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *MemoryStore) GetAgent(ctx context.Context, workspaceID, agentID string) (ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.agents[scopedKey(workspaceID, agentID)]
	if !ok || entry.deletedAt != nil {
		return ManagedAgent{}, ErrNotFound
	}
	return cloneManagedAgent(entry.agent), nil
}

func (s *MemoryStore) GetAgentBySlug(ctx context.Context, workspaceID, slug string) (ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.agents {
		if entry.agent.WorkspaceID == workspaceID && entry.agent.Slug == slug && entry.deletedAt == nil {
			return cloneManagedAgent(entry.agent), nil
		}
	}
	return ManagedAgent{}, ErrNotFound
}

func (s *MemoryStore) hasSlugConflictLocked(agent ManagedAgent) bool {
	for _, entry := range s.agents {
		if entry.deletedAt != nil || entry.agent.WorkspaceID != agent.WorkspaceID {
			continue
		}
		if entry.agent.Slug == agent.Slug && entry.agent.ID != agent.ID {
			return true
		}
	}
	return false
}

func (s *MemoryStore) SaveAgent(ctx context.Context, agent ManagedAgent, expectedRevision uint64) (ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hasSlugConflictLocked(agent) {
		return ManagedAgent{}, ErrConflict
	}
	if expectedRevision == 0 {
		return s.createAgentLocked(agent)
	}
	return s.updateAgentLocked(agent, expectedRevision)
}

func (s *MemoryStore) createAgentLocked(agent ManagedAgent) (ManagedAgent, error) {
	key := scopedKey(agent.WorkspaceID, agent.ID)
	if existing, exists := s.agents[key]; exists && existing.deletedAt == nil {
		return ManagedAgent{}, ErrConflict
	}
	agent.Revision = 1
	s.agents[key] = memoryAgentEntry{agent: cloneManagedAgent(agent)}
	return cloneManagedAgent(agent), nil
}

func (s *MemoryStore) updateAgentLocked(agent ManagedAgent, expectedRevision uint64) (ManagedAgent, error) {
	key := scopedKey(agent.WorkspaceID, agent.ID)
	existing, exists := s.agents[key]
	if !exists || existing.deletedAt != nil {
		return ManagedAgent{}, ErrNotFound
	}
	if existing.agent.Revision != expectedRevision {
		return ManagedAgent{}, ErrConflict
	}
	agent.Revision = expectedRevision + 1
	s.agents[key] = memoryAgentEntry{agent: cloneManagedAgent(agent)}
	return cloneManagedAgent(agent), nil
}

func (s *MemoryStore) DeleteAgent(ctx context.Context, workspaceID, agentID string, deletedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scopedKey(workspaceID, agentID)
	entry, ok := s.agents[key]
	if !ok || entry.deletedAt != nil {
		return ErrNotFound
	}
	if s.pendingSessions[key] > 0 || len(s.listSessionUsageLocked(workspaceID, agentID)) > 0 {
		return ErrAgentInUse
	}
	ts := deletedAt.UTC()
	entry.deletedAt = &ts
	s.agents[key] = entry
	for id, conn := range s.imConns {
		if conn.RevokedAt != nil || conn.WorkspaceID != workspaceID || conn.AgentID != agentID {
			continue
		}
		conn.Enabled = false
		conn.Health = IMHealthDisabled
		conn.RevokedAt = &ts
		conn.UpdatedAt = ts
		conn.Revision++
		s.imConns[id] = conn
		delete(s.imLeases, id)
	}
	return nil
}

func (s *MemoryStore) PublishVersion(ctx context.Context, version ManagedAgentVersion) (ManagedAgentVersion, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgentVersion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publishVersionLocked(version)
}

func (s *MemoryStore) publishVersionLocked(version ManagedAgentVersion) (ManagedAgentVersion, error) {
	key := scopedKey(version.WorkspaceID, version.AgentID)
	entry, ok := s.agents[key]
	if !ok || entry.deletedAt != nil {
		return ManagedAgentVersion{}, ErrNotFound
	}
	if version.Snapshot.Revision != 0 && entry.agent.Revision != version.Snapshot.Revision {
		return ManagedAgentVersion{}, ErrConflict
	}
	list := s.versions[key]
	nextVer := len(list) + 1
	version.Version = nextVer
	version = cloneManagedAgentVersion(version)
	version.Snapshot.PublishedVersion = &nextVer
	version.Snapshot.HasDraftChanges = false
	s.versions[key] = append(list, version)

	entry.agent.PublishedVersion = &nextVer
	entry.agent.HasDraftChanges = false
	entry.agent.Revision++
	entry.agent.UpdatedAt = version.PublishedAt
	s.agents[key] = entry
	return cloneManagedAgentVersion(version), nil
}

func (s *MemoryStore) GetVersion(ctx context.Context, workspaceID, agentID string, version int) (ManagedAgentVersion, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgentVersion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.versions[scopedKey(workspaceID, agentID)] {
		if v.Version == version {
			return cloneManagedAgentVersion(v), nil
		}
	}
	return ManagedAgentVersion{}, ErrNotFound
}

func (s *MemoryStore) LatestVersion(ctx context.Context, workspaceID, agentID string) (ManagedAgentVersion, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgentVersion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.versions[scopedKey(workspaceID, agentID)]
	if len(list) == 0 {
		return ManagedAgentVersion{}, ErrNotFound
	}
	latest := list[len(list)-1]
	return cloneManagedAgentVersion(latest), nil
}

func (s *MemoryStore) ListVersions(ctx context.Context, workspaceID, agentID string) ([]ManagedAgentVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.versions[scopedKey(workspaceID, agentID)]
	out := make([]ManagedAgentVersion, len(list))
	for i, v := range list {
		out[i] = cloneManagedAgentVersion(v)
	}
	return out, nil
}

func (s *MemoryStore) CreateSession(ctx context.Context, sess Session) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scopedKey(sess.WorkspaceID, sess.ID)
	if _, exists := s.sessions[key]; exists {
		return Session{}, ErrConflict
	}
	s.sessions[key] = cloneSession(sess)
	return cloneSession(sess), nil
}

func (s *MemoryStore) GetSession(ctx context.Context, workspaceID, sessionID string) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[scopedKey(workspaceID, sessionID)]
	if !ok {
		return Session{}, ErrNotFound
	}
	return cloneSession(sess), nil
}

func (s *MemoryStore) ListSessions(ctx context.Context, workspaceID, agentID string) ([]Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, 0)
	for _, sess := range s.sessions {
		if sess.WorkspaceID != workspaceID {
			continue
		}
		if agentID != "" && sess.AgentID != agentID {
			continue
		}
		out = append(out, cloneSession(sess))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *MemoryStore) AppendEvent(ctx context.Context, workspaceID string, evt SessionEvent) (SessionEvent, error) {
	if err := ctx.Err(); err != nil {
		return SessionEvent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	skey := scopedKey(workspaceID, evt.SessionID)
	if _, ok := s.sessions[skey]; !ok {
		return SessionEvent{}, ErrNotFound
	}
	list := s.events[skey]
	evt.Seq = uint64(len(list)) + 1
	cp := evt
	cp.Payload = append([]byte(nil), evt.Payload...)
	s.events[skey] = append(list, cp)
	_ = maps.Clone(s.sessions)
	return cp, nil
}

func (s *MemoryStore) ListEvents(ctx context.Context, workspaceID, sessionID string) ([]SessionEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	skey := scopedKey(workspaceID, sessionID)
	if _, ok := s.sessions[skey]; !ok {
		return nil, ErrNotFound
	}
	list := s.events[skey]
	out := make([]SessionEvent, len(list))
	for i, e := range list {
		e.Payload = append([]byte(nil), e.Payload...)
		out[i] = e
	}
	return out, nil
}
