package rolememory

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

// Settings 属于本人和角色，独立于正文、Release 与项目；模型不能修改。
// 独立业务记录复用 PostgreSQL CAS，设置不会混入记忆召回。
type Settings struct {
	AutoLearningPaused bool   `json:"autoLearningPaused"`
	Revision           uint64 `json:"revision"`
}
type SaveSettingsRequest struct {
	AgentID            string `json:"agentId"`
	AutoLearningPaused bool   `json:"autoLearningPaused"`
	ExpectedRevision   uint64 `json:"expectedRevision"`
	IdempotencyKey     string `json:"idempotencyKey"`
}

func (s *Store) settingsScope(ctx context.Context, p identity.Principal, action Action, agent string) (projectmemory.Scope, error) {
	return s.prepare(ctx, p, action, Scope{AgentID: agent, Kind: KindPreference, Audience: Audience{Kind: AudienceUser, ID: p.SubjectID}})
}
func (s *Store) Settings(ctx context.Context, p identity.Principal, agent string) (Settings, error) {
	scope, err := s.settingsScope(ctx, p, ActionRead, agent)
	if err != nil {
		return Settings{}, err
	}
	entries, err := s.settings.ListProjectMemories(ctx, scope, true)
	if err != nil {
		return Settings{}, mapBackendError(err)
	}
	if len(entries) == 0 {
		return Settings{}, nil
	}
	if len(entries) != 1 || entries[0].ID != "learning" || entries[0].DeletedAt != nil || entries[0].Disabled {
		return Settings{}, ErrUnavailable
	}
	var value Settings
	if json.Unmarshal([]byte(entries[0].Content), &value) != nil || value.Revision != 0 {
		return Settings{}, ErrUnavailable
	}
	value.Revision = entries[0].Revision
	return value, nil
}
func (s *Store) SaveSettings(ctx context.Context, p identity.Principal, q SaveSettingsRequest) (Settings, error) {
	if !validIdentifier(q.IdempotencyKey) {
		return Settings{}, ErrInvalid
	}
	scope, err := s.settingsScope(ctx, p, ActionWrite, q.AgentID)
	if err != nil {
		return Settings{}, err
	}
	value := Settings{AutoLearningPaused: q.AutoLearningPaused}
	raw, err := json.Marshal(value)
	if err != nil {
		return Settings{}, err
	}
	saved, err := s.settings.ApplyProjectMemory(ctx, projectmemory.Command{Operation: "project.memory.upsert", Scope: scope, Memory: api.ProjectMemory{ID: "learning", ProjectID: scope.ProjectID, Title: "角色自动学习设置", Content: string(raw)}, ExpectedRevision: q.ExpectedRevision, IdempotencyKey: q.IdempotencyKey})
	if err != nil {
		return Settings{}, mapBackendError(err)
	}
	value.Revision = saved.Revision
	return value, nil
}
