package employee

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf8"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const cultivationMaxProposals = 64

// CultivationPropose 直接接收角色 Prompt 或 Skill 引用建议并写入待检查草稿；
// 建议仍必须经过 verify/apply，不能绕过培养直接保存员工配置。
func (s *Service) CultivationPropose(ctx context.Context, p iam.Principal, key string, request CultivationProposeRequest) (Cultivation, error) {
	value, state, err := s.cultivationTarget(ctx, p, request.EmployeeID, request.ExecutionScope)
	if err != nil {
		return Cultivation{}, err
	}
	if len(request.Changes) == 0 || len(request.Changes) > cultivationMaxProposals {
		return Cultivation{}, ErrInvalid
	}
	// 重试先复用原命令结果；草稿已经推进时不能再用旧的 expectedRevision 判冲突。
	if replay, ok, e := s.cultivationReplay(ctx, p, key, "propose", request); e != nil || ok {
		return replay, e
	}
	if request.ExpectedEmployeeRevision != value.Revision || request.ExpectedRevision != state.Revision {
		return Cultivation{}, ErrRevisionConflict
	}
	proposed, err := sanitizeCultivationProposals(request.Changes, *value.Configuration)
	if err != nil {
		return Cultivation{}, err
	}
	return s.cultivationCommand(ctx, p, key, "propose", request, request.ExpectedRevision, func(tx CultivationTransaction) (Cultivation, error) {
		current, err := loadCultivationFor(tx, value, value.Revision)
		if err != nil {
			return Cultivation{}, err
		}
		// 员工配置已前进时先重算旧建议的基线与校验结论，避免已检查建议覆盖外部变更。
		rebaseCultivationChanges(&current, *value.Configuration, value.Revision)
		// 同一内容重复提出时保持幂等，不覆盖用户已编辑或未采用的既有建议。
		current.Changes = mergeCultivationChanges(current.Changes, proposed)
		current.Revision++
		return current, tx.Save(current, request.ExpectedRevision)
	})
}

func sanitizeCultivationProposals(proposals []CultivationProposal, configuration Configuration) ([]CultivationChange, error) {
	out := make([]CultivationChange, 0, len(proposals))
	seen := map[string]bool{}
	for index, proposal := range proposals {
		change, err := sanitizeCultivationProposal(proposal, configuration)
		if err != nil {
			return nil, err
		}
		if seen[change.ID] {
			change.ID += "-" + strconv.Itoa(index)
		}
		seen[change.ID] = true
		out = append(out, change)
	}
	return out, nil
}

// sanitizeCultivationProposal 只接受可由前端明确表达的三种意图：
// 角色正文、Skill 正文、Skill 引用引入/取消。引用建议的 after 由服务端生成，避免同一字段双关。
func sanitizeCultivationProposal(proposal CultivationProposal, configuration Configuration) (CultivationChange, error) {
	target, title := strings.TrimSpace(proposal.Target), strings.TrimSpace(proposal.Title)
	if utf8.RuneCountInString(title) > 120 {
		return CultivationChange{}, ErrInvalid
	}
	change := CultivationChange{
		Target:   target,
		Title:    title,
		After:    proposal.After,
		Tools:    uniqueCultivationValues(proposal.Tools, 20, 120),
		Sources:  uniqueCultivationValues(proposal.Sources, 20, 200),
		Selected: proposal.Selected == nil || *proposal.Selected,
	}
	switch target {
	case CultivationTargetRole:
		if err := applyCultivationRoleProposal(&change, proposal, configuration); err != nil {
			return CultivationChange{}, err
		}
	case CultivationTargetSkill:
		if err := applyCultivationSkillProposal(&change, proposal); err != nil {
			return CultivationChange{}, err
		}
		if change.Title == "" {
			change.Title = defaultSkillProposalTitle(change)
		}
	default:
		return CultivationChange{}, ErrInvalid
	}
	change.ID = cultivationProposalID(change)
	return change, nil
}

func applyCultivationRoleProposal(change *CultivationChange, proposal CultivationProposal, configuration Configuration) error {
	if proposal.Skill != nil || strings.TrimSpace(proposal.SkillID) != "" || proposal.Remove {
		return ErrInvalid
	}
	if !validCultivationText(change.After) {
		return ErrInvalid
	}
	change.Before = configuration.Instructions
	if change.Title == "" {
		change.Title = "角色 Prompt 调整"
	}
	return nil
}

func defaultSkillProposalTitle(change CultivationChange) string {
	if change.Skill != nil {
		return cultivationSkillProposalTitle(*change.Skill, change.Remove)
	}
	return "Skill 内容调整"
}

// applyCultivationSkillProposal 区分 Skill 正文与精确引用操作；引用操作不接受客户端正文。
func applyCultivationSkillProposal(change *CultivationChange, proposal CultivationProposal) error {
	skillID := strings.TrimSpace(proposal.SkillID)
	if proposal.Skill == nil {
		if proposal.Remove {
			return ErrInvalid
		}
		if !validCultivationText(change.After) {
			return ErrInvalid
		}
		change.SkillID = skillID
		return nil
	}
	ref, ok := normalizeCultivationSkillRef(*proposal.Skill)
	if !ok || skillID != "" || strings.TrimSpace(change.After) != "" {
		return ErrInvalid
	}
	change.Skill, change.Remove = &ref, proposal.Remove
	if proposal.Remove {
		change.Before = skillRefLabel(ref)
		change.After = "取消 Skill 引用 " + skillRefLabel(ref)
		return nil
	}
	change.After = "引入 Skill " + skillRefLabel(ref)
	return nil
}

// normalizeCultivationSkillRef 只接受精确版本，不接受 latest 或缺少摘要的引用。
func normalizeCultivationSkillRef(ref CapabilityRef) (CapabilityRef, bool) {
	ref.Kind, ref.Name = strings.TrimSpace(ref.Kind), strings.TrimSpace(ref.Name)
	ref.Version, ref.Digest = strings.TrimSpace(ref.Version), strings.TrimSpace(ref.Digest)
	ref.AssetID = strings.TrimSpace(ref.AssetID)
	if ref.Kind != "skill" || ref.Name == "" || len(ref.Name) > 200 || ref.Version == "" || ref.Version == "latest" || ref.Digest == "" {
		return CapabilityRef{}, false
	}
	return ref, true
}

func skillRefLabel(ref CapabilityRef) string {
	return ref.Name + "@" + ref.Version
}

func cultivationSkillProposalTitle(ref CapabilityRef, remove bool) string {
	prefix := "引入 Skill "
	if remove {
		prefix = "取消 Skill 引用 "
	}
	return truncateCultivationTitle(prefix + skillRefLabel(ref))
}

func truncateCultivationTitle(value string) string {
	runes := []rune(value)
	if len(runes) > 120 {
		return string(runes[:120])
	}
	return value
}

func cultivationProposalID(change CultivationChange) string {
	seed := change.Target + "\x00" + change.Title + "\x00" + change.After
	if change.Skill != nil {
		seed += "\x00" + change.Skill.Kind + ":" + change.Skill.Name + "@" + change.Skill.Version + "#" + change.Skill.Digest
	}
	if change.Remove {
		seed += "\x00remove"
	}
	hash := sha256.Sum256([]byte(seed))
	return "chg_" + hex.EncodeToString(hash[:12])
}
