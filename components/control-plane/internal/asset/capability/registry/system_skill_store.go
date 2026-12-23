package capabilityregistry

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
)

func (m *Memory) GetSystemSetting(_ context.Context, capabilityID string) (SystemSetting, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	setting, ok := m.systemSettings[capabilityID]
	if !ok {
		return SystemSetting{}, ErrNotFound
	}
	return setting, nil
}

func (m *Memory) ListEnabledSystemSettings(_ context.Context) ([]SystemSetting, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := []SystemSetting{}
	for _, setting := range m.systemSettings {
		if setting.System && setting.Enabled {
			result = append(result, setting)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CapabilityID < result[j].CapabilityID })
	return result, nil
}

func (m *Memory) SaveSystemSetting(_ context.Context, setting SystemSetting, expectedRevision uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	capability := m.capabilities[setting.CapabilityID]
	if capability == nil || !publishedPublicSkill(*capability) {
		return ErrNotFound
	}
	if setting.Enabled {
		version := capability.Tags["latest"]
		release, found := releaseByVersion(capability.Releases, version)
		if !found || release.YankedAt != nil || release.SHA256 == "" {
			return ErrInvalid
		}
	}
	previous := m.systemSettings[setting.CapabilityID]
	if previous.Revision != expectedRevision || setting.Revision != expectedRevision+1 {
		return ErrRevisionConflict
	}
	m.systemSettings[setting.CapabilityID] = setting
	return nil
}

func (repository *PostgresRepository) GetSystemSetting(ctx context.Context, capabilityID string) (SystemSetting, error) {
	if repository == nil || repository.pool == nil || capabilityID == "" {
		return SystemSetting{}, ErrInvalid
	}
	var setting SystemSetting
	err := repository.pool.QueryRow(ctx, `SELECT capability_id,is_system,enabled,revision,updated_at FROM capability_registry_system_skills WHERE capability_id=$1`, capabilityID).Scan(&setting.CapabilityID, &setting.System, &setting.Enabled, &setting.Revision, &setting.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SystemSetting{}, ErrNotFound
	}
	if err != nil {
		return SystemSetting{}, fmt.Errorf("read System Skill setting: %w", err)
	}
	return setting, nil
}

func (repository *PostgresRepository) ListEnabledSystemSettings(ctx context.Context) ([]SystemSetting, error) {
	if repository == nil || repository.pool == nil {
		return nil, ErrInvalid
	}
	rows, err := repository.pool.Query(ctx, `SELECT capability_id,is_system,enabled,revision,updated_at FROM capability_registry_system_skills WHERE is_system AND enabled ORDER BY capability_id`)
	if err != nil {
		return nil, fmt.Errorf("list enabled System Skills: %w", err)
	}
	defer rows.Close()
	result := []SystemSetting{}
	for rows.Next() {
		var setting SystemSetting
		if err := rows.Scan(&setting.CapabilityID, &setting.System, &setting.Enabled, &setting.Revision, &setting.UpdatedAt); err != nil {
			return nil, fmt.Errorf("read enabled System Skill: %w", err)
		}
		result = append(result, setting)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list enabled System Skills: %w", err)
	}
	return result, nil
}

// SaveSystemSetting 将发布状态复核与 CAS 放入同一事务，防止并发取消发布后
// 新配置仍被标为 enabled。公开 Release 的正文始终从 Registry BlobStore 读取。
func (repository *PostgresRepository) SaveSystemSetting(ctx context.Context, setting SystemSetting, expectedRevision uint64) error {
	if repository == nil || repository.pool == nil || setting.CapabilityID == "" || setting.Revision != expectedRevision+1 || setting.UpdatedAt == nil || setting.Enabled && !setting.System {
		return ErrInvalid
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin System Skill setting transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var scope Scope
	var kind Kind
	if err := tx.QueryRow(ctx, `SELECT scope,kind FROM capability_registry_capabilities WHERE id=$1 FOR UPDATE`, setting.CapabilityID).Scan(&scope, &kind); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("lock System Skill capability: %w", err)
	}
	if scope != ScopePublic || kind != KindSkill {
		return ErrNotFound
	}
	var published bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM capability_registry_releases WHERE capability_id=$1)`, setting.CapabilityID).Scan(&published)
	if err != nil {
		return fmt.Errorf("check System Skill publication: %w", err)
	}
	if !published {
		return ErrNotFound
	}
	if setting.Enabled {
		var active bool
		err = tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM capability_registry_tags t JOIN capability_registry_releases r
			ON r.capability_id=t.capability_id AND r.version=t.version
			WHERE t.capability_id=$1 AND t.name='latest' AND r.yanked_at IS NULL AND r.sha256 <> ''
		)`, setting.CapabilityID).Scan(&active)
		if err != nil {
			return fmt.Errorf("check active System Skill release: %w", err)
		}
		if !active {
			return ErrInvalid
		}
	}
	var previous uint64
	err = tx.QueryRow(ctx, `SELECT revision FROM capability_registry_system_skills WHERE capability_id=$1 FOR UPDATE`, setting.CapabilityID).Scan(&previous)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read System Skill revision: %w", err)
	}
	if previous != expectedRevision {
		return ErrRevisionConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO capability_registry_system_skills (capability_id,is_system,enabled,revision,updated_at)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (capability_id) DO UPDATE SET is_system=EXCLUDED.is_system,enabled=EXCLUDED.enabled,
			revision=EXCLUDED.revision,updated_at=EXCLUDED.updated_at`, setting.CapabilityID, setting.System, setting.Enabled, setting.Revision, setting.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save System Skill setting: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit System Skill setting: %w", err)
	}
	return nil
}
