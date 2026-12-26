package autopilot

import (
	"context"
	"sort"
	"strings"
	"time"
)

type memoryIMLease struct {
	owner     string
	token     string
	expiresAt time.Time
}

func imRouteKey(connectionID, chatID, threadKey string) string {
	return connectionID + "\x00" + chatID + "\x00" + threadKey
}

func imDedupKey(connectionID, eventID string) string {
	return connectionID + "\x00" + eventID
}

func cloneIMConnection(c IMConnection) IMConnection {
	if c.RevokedAt != nil {
		ts := *c.RevokedAt
		c.RevokedAt = &ts
	}
	return c
}

func (s *MemoryStore) checkIMAppClaim(ctx context.Context, workspaceID, agentID, provider, providerFamily, appID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var selfID string
	if existing, ok := s.findAgentProviderConnLocked(workspaceID, agentID, provider); ok {
		selfID = existing.ID
	}
	return s.activeAppClaimConflictLocked(IMConnection{
		ID:             selfID,
		ProviderFamily: providerFamily,
		AppID:          strings.TrimSpace(appID),
	})
}

func (s *MemoryStore) activeAppClaimConflictLocked(conn IMConnection) error {
	for _, existing := range s.imConns {
		if existing.RevokedAt != nil || existing.ID == conn.ID {
			continue
		}
		if existing.ProviderFamily == conn.ProviderFamily && existing.AppID == conn.AppID {
			name := existing.AgentID
			if holder, ok := s.agents[scopedKey(existing.WorkspaceID, existing.AgentID)]; ok && holder.agent.Name != "" {
				name = holder.agent.Name
			}
			return &IMAppAlreadyBoundError{AppID: conn.AppID, HolderKind: "managed_agent", HolderName: name, HolderID: existing.AgentID}
		}
	}
	return nil
}

func (s *MemoryStore) findAgentProviderConnLocked(workspaceID, agentID, provider string) (IMConnection, bool) {
	for _, existing := range s.imConns {
		if existing.RevokedAt != nil {
			continue
		}
		if existing.WorkspaceID == workspaceID && existing.AgentID == agentID && existing.Provider == provider {
			return existing, true
		}
	}
	return IMConnection{}, false
}

// UpsertIMConnection 写入或更新一条未撤销的托管 Agent IM 连接，并强制检查跨 Agent 应用唯一占用。
func (s *MemoryStore) UpsertIMConnection(ctx context.Context, conn IMConnection) (IMConnection, error) {
	if err := ctx.Err(); err != nil {
		return IMConnection{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.findAgentProviderConnLocked(conn.WorkspaceID, conn.AgentID, conn.Provider); ok {
		conn.ID = existing.ID
		conn.CreatedAt = existing.CreatedAt
		conn.Revision = existing.Revision + 1
	} else {
		conn.Revision = 1
	}
	if err := s.activeAppClaimConflictLocked(conn); err != nil {
		return IMConnection{}, err
	}
	s.imConns[conn.ID] = cloneIMConnection(conn)
	return cloneIMConnection(conn), nil
}

func (s *MemoryStore) upsertIMBindingTx(ctx context.Context, workspaceID, agentID string, conn IMConnection, binding IMChannelBinding, updatedBy string, now time.Time) (IMConnection, ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scopedKey(workspaceID, agentID)
	entry, ok := s.agents[key]
	if !ok || entry.deletedAt != nil {
		return IMConnection{}, ManagedAgent{}, ErrNotFound
	}
	if existing, found := s.findAgentProviderConnLocked(conn.WorkspaceID, conn.AgentID, conn.Provider); found {
		conn.ID = existing.ID
		conn.CreatedAt = existing.CreatedAt
		conn.Revision = existing.Revision + 1
	} else {
		conn.Revision = 1
	}
	if err := s.activeAppClaimConflictLocked(conn); err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	stored := cloneIMConnection(conn)
	s.imConns[stored.ID] = stored
	binding.ConnectionID = stored.ID
	upsertIMBinding(&entry.agent.Channels, binding)
	entry.agent.UpdatedBy = updatedBy
	entry.agent.UpdatedAt = now
	entry.agent.HasDraftChanges = true
	entry.agent.Revision++
	s.agents[key] = entry
	return cloneIMConnection(stored), cloneManagedAgent(entry.agent), nil
}

func (s *MemoryStore) setIMBindingStateTx(ctx context.Context, workspaceID, agentID, provider string, enabled bool, _ bool, updatedBy string, now time.Time, build func(IMConnection, bool) IMChannelBinding) (IMConnection, ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return IMConnection{}, ManagedAgent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scopedKey(workspaceID, agentID)
	entry, ok := s.agents[key]
	if !ok || entry.deletedAt != nil {
		return IMConnection{}, ManagedAgent{}, ErrNotFound
	}
	conn, found := s.findAgentProviderConnLocked(workspaceID, agentID, provider)
	if !found {
		return IMConnection{}, ManagedAgent{}, ErrNotFound
	}
	conn.Enabled = enabled
	if enabled {
		conn.Health = IMHealthPending
	} else {
		conn.Health = IMHealthDisabled
	}
	conn.HealthReason = ""
	conn.Revision++
	conn.UpdatedBy = updatedBy
	conn.UpdatedAt = now.UTC()
	s.imConns[conn.ID] = cloneIMConnection(conn)
	upsertIMBinding(&entry.agent.Channels, build(conn, entry.agent.PublishedVersion != nil))
	entry.agent.UpdatedBy = updatedBy
	entry.agent.UpdatedAt = now
	entry.agent.Revision++
	s.agents[key] = entry
	return cloneIMConnection(conn), cloneManagedAgent(entry.agent), nil
}

func (s *MemoryStore) unbindIMBindingTx(ctx context.Context, workspaceID, agentID, provider, updatedBy string, now time.Time) (ManagedAgent, error) {
	if err := ctx.Err(); err != nil {
		return ManagedAgent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scopedKey(workspaceID, agentID)
	entry, ok := s.agents[key]
	if !ok || entry.deletedAt != nil {
		return ManagedAgent{}, ErrNotFound
	}
	conn, found := s.findAgentProviderConnLocked(workspaceID, agentID, provider)
	if !found {
		return ManagedAgent{}, ErrNotFound
	}
	ts := now.UTC()
	conn.Enabled = false
	conn.Health = IMHealthDisabled
	conn.RevokedAt = &ts
	conn.UpdatedAt = ts
	conn.Revision++
	s.imConns[conn.ID] = conn
	delete(s.imLeases, conn.ID)
	removeIMBinding(&entry.agent.Channels, provider)
	entry.agent.UpdatedBy = updatedBy
	entry.agent.UpdatedAt = now
	entry.agent.Revision++
	s.agents[key] = entry
	return cloneManagedAgent(entry.agent), nil
}

func (s *MemoryStore) GetIMConnection(ctx context.Context, connectionID string) (IMConnection, error) {
	if err := ctx.Err(); err != nil {
		return IMConnection{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.imConns[connectionID]
	if !ok || conn.RevokedAt != nil {
		return IMConnection{}, ErrNotFound
	}
	return cloneIMConnection(conn), nil
}

// GetIMConnectionByAgentProvider 按工作区、Agent 与渠道查找未撤销的 IM 连接。
func (s *MemoryStore) GetIMConnectionByAgentProvider(ctx context.Context, workspaceID, agentID, provider string) (IMConnection, error) {
	if err := ctx.Err(); err != nil {
		return IMConnection{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.findAgentProviderConnLocked(workspaceID, agentID, provider)
	if !ok {
		return IMConnection{}, ErrNotFound
	}
	return cloneIMConnection(conn), nil
}

// ListActiveIMConnections 返回全部未撤销且已启用的托管 Agent IM 连接。
func (s *MemoryStore) ListActiveIMConnections(ctx context.Context) ([]IMConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]IMConnection, 0)
	for _, conn := range s.imConns {
		if conn.RevokedAt == nil && conn.Enabled {
			out = append(out, cloneIMConnection(conn))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// SetIMConnectionEnabled 切换 IM 连接启用状态并递增 Revision。
func (s *MemoryStore) SetIMConnectionEnabled(ctx context.Context, workspaceID, agentID, provider string, enabled bool, updatedBy string, now time.Time) (IMConnection, error) {
	if err := ctx.Err(); err != nil {
		return IMConnection{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.findAgentProviderConnLocked(workspaceID, agentID, provider)
	if !ok {
		return IMConnection{}, ErrNotFound
	}
	conn.Enabled = enabled
	if enabled {
		conn.Health = IMHealthPending
		conn.HealthReason = ""
	} else {
		conn.Health = IMHealthDisabled
		conn.HealthReason = ""
	}
	conn.Revision++
	conn.UpdatedBy = updatedBy
	conn.UpdatedAt = now.UTC()
	s.imConns[conn.ID] = cloneIMConnection(conn)
	return cloneIMConnection(conn), nil
}

// RevokeIMConnection 撤销指定 Agent 的某渠道连接并释放应用占用。
func (s *MemoryStore) RevokeIMConnection(ctx context.Context, workspaceID, agentID, provider string, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.findAgentProviderConnLocked(workspaceID, agentID, provider)
	if !ok {
		return ErrNotFound
	}
	ts := now.UTC()
	conn.Enabled = false
	conn.Health = IMHealthDisabled
	conn.RevokedAt = &ts
	conn.UpdatedAt = ts
	conn.Revision++
	s.imConns[conn.ID] = conn
	delete(s.imLeases, conn.ID)
	return nil
}

// RevokeAgentIMConnections 撤销指定 Agent 下所有未撤销的 IM 连接。
func (s *MemoryStore) RevokeAgentIMConnections(ctx context.Context, workspaceID, agentID string, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := now.UTC()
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

// UpdateIMConnectionHealth 更新连接的运行时健康状态。
func (s *MemoryStore) UpdateIMConnectionHealth(ctx context.Context, connectionID, health, reason string, now time.Time) (IMConnection, error) {
	if err := ctx.Err(); err != nil {
		return IMConnection{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	conn, ok := s.imConns[connectionID]
	if !ok || conn.RevokedAt != nil {
		return IMConnection{}, ErrNotFound
	}
	conn.Health = health
	conn.HealthReason = reason
	conn.UpdatedAt = now.UTC()
	s.imConns[connectionID] = cloneIMConnection(conn)
	return cloneIMConnection(conn), nil
}

// AcquireIMLease 抢占或续租多副本连接租约。
func (s *MemoryStore) AcquireIMLease(ctx context.Context, connectionID, owner, token string, ttl time.Duration, now time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := now.UTC()
	if cur, ok := s.imLeases[connectionID]; ok && cur.expiresAt.After(ts) && (cur.owner != owner || cur.token != token) {
		return false, nil
	}
	s.imLeases[connectionID] = memoryIMLease{owner: owner, token: token, expiresAt: ts.Add(ttl)}
	return true, nil
}

// ReleaseIMLease 释放由当前 owner 与 token 持有的租约。
func (s *MemoryStore) ReleaseIMLease(ctx context.Context, connectionID, owner, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.imLeases[connectionID]; ok && cur.owner == owner && cur.token == token {
		delete(s.imLeases, connectionID)
	}
	return nil
}

// RecordIMInboundEvent 幂等记录入站事件 ID，首次返回 true，重复返回 false。
func (s *MemoryStore) RecordIMInboundEvent(ctx context.Context, connectionID, eventID string, now time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := imDedupKey(connectionID, eventID)
	if _, exists := s.imDedup[key]; exists {
		return false, nil
	}
	s.imDedup[key] = now.UTC()
	return true, nil
}

// GetIMRoute 读取指定聊天的托管 Agent 会话路由。
func (s *MemoryStore) GetIMRoute(ctx context.Context, connectionID, chatID, threadKey string) (IMRoute, error) {
	if err := ctx.Err(); err != nil {
		return IMRoute{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	route, ok := s.imRoutes[imRouteKey(connectionID, chatID, threadKey)]
	if !ok {
		return IMRoute{}, ErrNotFound
	}
	return route, nil
}

// SaveIMRoute 写入或更新聊天到托管 Agent 会话的路由。
func (s *MemoryStore) SaveIMRoute(ctx context.Context, route IMRoute) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.imRoutes[imRouteKey(route.ConnectionID, route.ChatID, route.ThreadKey)] = route
	return nil
}

// DeleteIMRoute 删除指定聊天的会话路由（用于 /new 或 /reset）。
func (s *MemoryStore) DeleteIMRoute(ctx context.Context, connectionID, chatID, threadKey string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.imRoutes, imRouteKey(connectionID, chatID, threadKey))
	return nil
}
