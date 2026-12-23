package environmentconfig

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// storedCapabilities 是一个环境行的能力清单原文。
type storedCapabilities struct {
	ID  string
	Raw []byte
}

// migrateCapabilityRefs 清除存量环境中失效的名称型 Skill 引用，并升级带资产 ID 的旧 MCP 引用。
// 清单以原文为条件更新，保留环境 revision 和并发保存的变更。
func (r *PostgresRepository) migrateCapabilityRefs(c context.Context) error {
	rows, err := r.pool.Query(c, `SELECT id,capabilities FROM environment_config_environments WHERE capabilities<>'[]'::jsonb`)
	if err != nil {
		return err
	}
	stored, err := pgx.CollectRows(rows, pgx.RowToStructByPos[storedCapabilities])
	if err != nil {
		return err
	}
	for _, row := range stored {
		if err = r.migrateEnvironmentCapabilities(c, row); err != nil {
			return err
		}
	}
	return nil
}

// migrateEnvironmentCapabilities 转换并写回一个环境的能力清单。
func (r *PostgresRepository) migrateEnvironmentCapabilities(c context.Context, row storedCapabilities) error {
	var capabilities []Capability
	if err := json.Unmarshal(row.Raw, &capabilities); err != nil {
		return err
	}
	current := make([]Capability, 0, len(capabilities))
	for _, capability := range capabilities {
		if !retiredRegistrySkillReference(capability) {
			current = append(current, capability)
		}
	}
	migrated, changed := migrateCapabilities(current)
	for _, capability := range migrated {
		if _, ok := MigrateCapability(capability); !ok {
			slog.Warn("environment capability needs user action", "environmentId", row.ID, "kind", capability.Kind, "ref", capability.Ref)
		}
	}
	if !changed && len(current) == len(capabilities) {
		return nil
	}
	// []Capability 只含字符串字段，编码不会失败。
	encoded, _ := encodeCapabilities(migrated)
	_, err := r.pool.Exec(c, `UPDATE environment_config_environments SET capabilities=$2 WHERE id=$1 AND capabilities=$3::jsonb`, row.ID, encoded, row.Raw)
	return err
}

// retiredRegistrySkillReference 只供 PostgreSQL 升级识别已经失效的历史记录。
func retiredRegistrySkillReference(capability Capability) bool {
	if capability.Kind != CapabilityKindSkill {
		return false
	}
	ref, err := automation.ParseCapabilityRef(capability.Ref)
	if err != nil {
		name, _, ok := strings.Cut(capability.Ref, "@")
		return ok && capabilityName.MatchString(name)
	}
	if ref.Kind != automation.CapabilitySkill || !capabilityName.MatchString(capability.Name) {
		return false
	}
	namespace := uuid.MustParse("5c2e8b41-0d7a-4f63-9e15-3ba26cd04719")
	retiredID := uuid.NewSHA1(namespace, []byte("capability-registry/skill/"+capability.Name))
	return ref.AssetID == retiredID.String()
}
