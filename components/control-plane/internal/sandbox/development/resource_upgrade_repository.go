package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/locksession"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// SavePersonalEnvironmentResourceUpgrade 原子提交 CPU/MEM 与层级快照并清理恢复记录；
// 输入必须带现有 revision，冲突不会覆盖新状态；不写镜像、PVC 或持久配置。
func (r *PostgresRepository) SavePersonalEnvironmentResourceUpgrade(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return PersonalEnvironment{}, err
	}
	if err := value.validateForSave(); err != nil {
		return PersonalEnvironment{}, err
	}
	if value.ResourceUpgradeJSON == nil {
		value.ResourceUpgradeJSON = json.RawMessage("null")
	}
	tier := sandboxsettings.NormalizeTier(value.Tier)
	saved, err := scanPersonalEnvironment(locksession.Query(ctx, r.query).QueryRow(ctx,
		"UPDATE user_personal_development_environments SET resource_upgrade_receipt_json=resource_upgrade_json,size=$3,tier=$13,cpu_millis=$4,memory_mib=$5,cpu_limit_millis=$6,memory_limit_mib=$7,template_ref=$8,resource_upgrade_json=$9,observed_state=$10,revision=revision+1,updated_at=$11 WHERE id=$1 AND user_id=$2 AND revision=$12 RETURNING "+personalEnvironmentColumns,
		value.ID, value.UserID, value.Size, value.CPUMillis, value.MemoryMiB, value.CPULimitMillis, value.MemoryLimitMiB, value.TemplateRef, value.ResourceUpgradeJSON, value.ObservedState, value.UpdatedAt, expected, tier))
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return PersonalEnvironment{}, ErrPersonalEnvironmentRevisionConflict
	}
	return saved, err
}
