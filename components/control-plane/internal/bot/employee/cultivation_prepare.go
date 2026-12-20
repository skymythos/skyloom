package employee

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// CultivationPlanRequest 只携带服务端已重新鉴权并读取的资料，模型建议不是权限或采用证明。
type CultivationPlanRequest struct {
	Employee    Instance
	WorkspaceID string
	Guidance    string
	Materials   []CultivationMaterial
}

// CultivationPlanner 把授权资料与带教说明整理为角色 Prompt 和 Skill/SOP 候选。
type CultivationPlanner interface {
	PlanCultivation(context.Context, iam.Principal, CultivationPlanRequest) ([]CultivationChange, error)
}

// CultivationMaterialReader 在准备或校验时按当前调用者重新读取在线资料正文。
// 第二个返回值为空表示可读；否则是稳定的不可读原因，不能伪造成正文。
type CultivationMaterialReader interface {
	ReadCultivationMaterial(context.Context, iam.Principal, CultivationMaterial, ExecutionScope) (string, string)
}

// CultivationSkillPublisher 为经确认的 Skill/SOP 建议发布真实能力版本。
type CultivationSkillPublisher interface {
	PublishCultivationSkill(context.Context, iam.Principal, Instance, CultivationChange, ExecutionScope) (CapabilityRef, error)
}

// CultivationSkillResolver 按当前调用者重新确认一条精确 Skill 引用可见且未下架。
// 第一个返回值为 false 表示引用不可用；error 只表示依赖读取失败，不能当成“引用不存在”。
type CultivationSkillResolver interface {
	ResolveCultivationSkill(context.Context, iam.Principal, ExecutionScope, CapabilityRef) (bool, error)
}

// CultivationPrepare 重新读取材料、调用规划并持久化建议；模型调用在存储事务外完成。
func (s *Service) CultivationPrepare(ctx context.Context, p iam.Principal, key string, request CultivationPrepareRequest) (Cultivation, error) {
	value, state, err := s.cultivationTarget(ctx, p, request.EmployeeID, request.ExecutionScope)
	if err != nil {
		return Cultivation{}, err
	}
	if replay, ok, err := s.cultivationReplay(ctx, p, key, "prepare", request); err != nil || ok {
		return replay, err
	}
	inputs, err := s.cultivationPlanInputs(ctx, p, value, state, request)
	if err != nil {
		return Cultivation{}, err
	}
	planned, err := s.planner.PlanCultivation(ctx, p, inputs)
	if err != nil {
		return Cultivation{}, err
	}
	changes, err := sanitizeCultivationChanges(planned, *value.Configuration)
	if err != nil {
		return Cultivation{}, err
	}
	return s.cultivationCommand(ctx, p, key, "prepare", request, request.ExpectedRevision, func(tx CultivationTransaction) (Cultivation, error) {
		current, err := loadCultivationFor(tx, value, value.Revision)
		if err != nil {
			return Cultivation{}, err
		}
		rebaseCultivationChanges(&current, *value.Configuration, value.Revision)
		current.Changes = mergeCultivationChanges(current.Changes, changes)
		current.Revision++
		return current, tx.Save(current, request.ExpectedRevision)
	})
}

// cultivationPlanInputs 在调用模型前核对员工/草稿基线，并只保留当前调用者可读的材料。
func (s *Service) cultivationPlanInputs(ctx context.Context, p iam.Principal, value Instance, state Cultivation, request CultivationPrepareRequest) (CultivationPlanRequest, error) {
	if request.ExpectedRevision != state.Revision || request.ExpectedEmployeeRevision != value.Revision {
		return CultivationPlanRequest{}, ErrRevisionConflict
	}
	if s.planner == nil {
		return CultivationPlanRequest{}, ErrUnavailable
	}
	materials := s.readCultivationMaterials(ctx, p, state.Materials, request.ExecutionScope)
	if !hasReadableCultivationInput(materials, state.Guidance) {
		return CultivationPlanRequest{}, ErrInvalid
	}
	return CultivationPlanRequest{Employee: value, WorkspaceID: request.WorkspaceID, Guidance: state.Guidance, Materials: materials}, nil
}

// CultivationVerify 只做确定性格式、基础配置和依赖检查；不声称质量或试跑结果。
func (s *Service) CultivationVerify(ctx context.Context, p iam.Principal, key string, request CultivationVerifyRequest) (Cultivation, error) {
	value, state, err := s.cultivationTarget(ctx, p, request.EmployeeID, request.ExecutionScope)
	if err != nil {
		return Cultivation{}, err
	}
	if replay, ok, err := s.cultivationReplay(ctx, p, key, "verify", request); err != nil || ok {
		return replay, err
	}
	if value.Revision != state.BaseEmployeeRevision {
		return Cultivation{}, ErrRevisionConflict
	}
	return s.cultivationCommand(ctx, p, key, "verify", request, request.ExpectedRevision, func(tx CultivationTransaction) (Cultivation, error) {
		current, err := loadCultivationFor(tx, value, value.Revision)
		if err != nil {
			return Cultivation{}, err
		}
		if current.BaseEmployeeRevision != value.Revision {
			return Cultivation{}, ErrRevisionConflict
		}
		for i := range current.Changes {
			if !current.Changes[i].Selected || current.Changes[i].Verified {
				continue
			}
			errors := s.verifyCultivationChange(ctx, p, request.ExecutionScope, current.Changes[i], *value.Configuration)
			current.Changes[i].ValidationErrors = errors
			current.Changes[i].Verified = len(errors) == 0
		}
		current.Revision++
		return current, tx.Save(current, request.ExpectedRevision)
	})
}

// CultivationApply 只应用已选且已校验的改进；未选项保持待处理，不覆盖用户未采用的草稿。
func (s *Service) CultivationApply(ctx context.Context, p iam.Principal, key string, request CultivationApplyRequest) (Cultivation, error) {
	value, state, err := s.cultivationTarget(ctx, p, request.EmployeeID, request.ExecutionScope)
	if err != nil {
		return Cultivation{}, err
	}
	if replay, ok, err := s.cultivationReplay(ctx, p, "cultivation-apply-state-"+key, "apply", request); err != nil || ok {
		return replay, err
	}
	if request.ExpectedRevision != state.Revision || request.ExpectedEmployeeRevision != value.Revision || state.BaseEmployeeRevision != value.Revision {
		return Cultivation{}, ErrRevisionConflict
	}
	configuration, applied, err := s.buildCultivationConfiguration(ctx, p, value, state, request.ExecutionScope)
	if err != nil {
		return Cultivation{}, err
	}
	saved, err := s.saveConfiguration(ctx, p, "cultivation-apply-"+key, SaveRequest{EmployeeID: value.EmployeeID, ExpectedRevision: value.Revision, DisplayName: value.DisplayName, Configuration: configuration, ExecutionScope: request.ExecutionScope})
	if err != nil {
		return Cultivation{}, err
	}
	return s.cultivationCommand(ctx, p, "cultivation-apply-state-"+key, "apply", request, request.ExpectedRevision, func(tx CultivationTransaction) (Cultivation, error) {
		current, err := loadCultivationFor(tx, value, saved.Revision)
		if err != nil {
			return Cultivation{}, err
		}
		finishCultivationApply(&current, saved, applied)
		current.Revision++
		return current, tx.Save(current, request.ExpectedRevision)
	})
}

func (s *Service) buildCultivationConfiguration(ctx context.Context, p iam.Principal, value Instance, state Cultivation, scope ExecutionScope) (Configuration, []string, error) {
	if value.Configuration == nil {
		return Configuration{}, nil, ErrInvalid
	}
	configuration := *value.Configuration
	configuration.Capabilities = append([]CapabilityRef(nil), value.Configuration.Capabilities...)
	applied := []string{}
	roleApplied := false
	for _, change := range state.Changes {
		if !change.Selected {
			continue
		}
		// 检查后可能发生下架或撤权，写入配置前重新确认当前依赖。
		if !change.Verified || len(s.verifyCultivationTarget(ctx, p, scope, change, configuration)) != 0 {
			return Configuration{}, nil, ErrNotReady
		}
		if err := s.applyCultivationChange(ctx, p, value, change, scope, &configuration, &roleApplied); err != nil {
			return Configuration{}, nil, err
		}
		applied = append(applied, change.ID)
	}
	if len(applied) == 0 {
		return Configuration{}, nil, ErrInvalid
	}
	return configuration, applied, nil
}

// applyCultivationChange 只处理已校验的单项建议；角色最多替换一次，Skill 引用引入/取消不改写内容。
func (s *Service) applyCultivationChange(ctx context.Context, p iam.Principal, value Instance, change CultivationChange, scope ExecutionScope, configuration *Configuration, roleApplied *bool) error {
	switch {
	case change.Target == CultivationTargetRole:
		if *roleApplied {
			return ErrInvalid
		}
		configuration.Instructions, *roleApplied = change.After, true
		return nil
	case change.Skill != nil && change.Remove:
		refs, removed := removeSkillReference(configuration.Capabilities, *change.Skill)
		if !removed {
			return ErrInvalid
		}
		configuration.Capabilities = refs
		return nil
	case change.Skill != nil:
		configuration.Capabilities = upsertCapability(configuration.Capabilities, *change.Skill)
		return nil
	default:
		ref, err := s.publishCultivationSkill(ctx, p, value, change, scope)
		if err != nil {
			return err
		}
		configuration.Capabilities = upsertCapability(configuration.Capabilities, ref)
		return nil
	}
}

func (s *Service) publishCultivationSkill(ctx context.Context, p iam.Principal, value Instance, change CultivationChange, scope ExecutionScope) (CapabilityRef, error) {
	if s.skillPublisher == nil {
		return CapabilityRef{}, ErrUnavailable
	}
	return s.skillPublisher.PublishCultivationSkill(ctx, p, value, change, scope)
}

func upsertCapability(refs []CapabilityRef, value CapabilityRef) []CapabilityRef {
	for i := range refs {
		if refs[i].Kind == value.Kind && refs[i].Name == value.Name {
			refs[i] = value
			return refs
		}
	}
	return append(refs, value)
}

// removeSkillReference 按 kind + name 移除已绑定 Skill；版本由当前绑定决定。
func removeSkillReference(refs []CapabilityRef, value CapabilityRef) ([]CapabilityRef, bool) {
	out := make([]CapabilityRef, 0, len(refs))
	removed := false
	for _, ref := range refs {
		if ref.Kind == value.Kind && ref.Name == value.Name {
			removed = true
			continue
		}
		out = append(out, ref)
	}
	return out, removed
}

// finishCultivationApply 删除已应用建议，并把未应用建议重新落到应用后的员工基线。
func finishCultivationApply(current *Cultivation, saved Instance, applied []string) {
	current.Changes = removeCultivationChanges(current.Changes, applied)
	if saved.Configuration != nil {
		rebaseCultivationChanges(current, *saved.Configuration, saved.Revision)
		return
	}
	current.BaseEmployeeRevision = saved.Revision
}

func removeCultivationChanges(changes []CultivationChange, applied []string) []CultivationChange {
	drop := map[string]bool{}
	for _, id := range applied {
		drop[id] = true
	}
	out := make([]CultivationChange, 0, len(changes))
	for _, change := range changes {
		if !drop[change.ID] {
			out = append(out, change)
		}
	}
	return out
}

// readCultivationMaterials 只把可读正文交给规划器；在线正文永不出现在返回给浏览器的状态里。
func (s *Service) readCultivationMaterials(ctx context.Context, p iam.Principal, materials []CultivationMaterial, scope ExecutionScope) []CultivationMaterial {
	out := make([]CultivationMaterial, 0, len(materials))
	for _, material := range materials {
		material.Available, material.UnavailableReason = false, ""
		if material.Kind == CultivationMaterialMarkdown {
			material.Available = true
			out = append(out, material)
			continue
		}
		if s.materials == nil {
			material.UnavailableReason = "material_reader_unavailable"
			out = append(out, material)
			continue
		}
		content, reason := s.materials.ReadCultivationMaterial(ctx, p, material, scope)
		if reason == "" && strings.TrimSpace(content) != "" && len(content) <= cultivationMaxBody {
			material.Content, material.Available = content, true
		} else if reason == "" {
			material.UnavailableReason = "material_empty"
		} else {
			material.UnavailableReason = reason
		}
		out = append(out, material)
	}
	return out
}

// resolveMaterials 刷新在线可用性并去掉正文，供 Get/Save 回读。
func (s *Service) resolveMaterials(ctx context.Context, p iam.Principal, materials []CultivationMaterial, scope ExecutionScope) []CultivationMaterial {
	read := s.readCultivationMaterials(ctx, p, materials, scope)
	for i := range read {
		if read[i].Kind != CultivationMaterialMarkdown {
			read[i].Content = ""
		}
	}
	return read
}

func hasReadableCultivationInput(materials []CultivationMaterial, guidance string) bool {
	if strings.TrimSpace(guidance) != "" {
		return true
	}
	for _, material := range materials {
		if material.Available {
			return true
		}
	}
	return false
}

func sanitizeCultivationChanges(planned []CultivationChange, configuration Configuration) ([]CultivationChange, error) {
	out := make([]CultivationChange, 0, len(planned))
	seen := map[string]bool{}
	for index, change := range planned {
		value, err := sanitizeCultivationChange(change, configuration)
		if err != nil {
			return nil, err
		}
		if value.ID == "" || seen[value.ID] {
			value.ID = cultivationChangeID(value.Target, value.Title, value.After) + "-" + strconv.Itoa(index)
		}
		seen[value.ID] = true
		out = append(out, value)
	}
	return out, nil
}

func sanitizeCultivationChange(change CultivationChange, configuration Configuration) (CultivationChange, error) {
	change.Target, change.Title = strings.TrimSpace(change.Target), strings.TrimSpace(change.Title)
	if change.Target != CultivationTargetRole && change.Target != CultivationTargetSkill {
		return CultivationChange{}, ErrInvalid
	}
	if change.Title == "" || utf8.RuneCountInString(change.Title) > 120 || !validCultivationText(change.After) {
		return CultivationChange{}, ErrInvalid
	}
	change.Sources = uniqueCultivationValues(change.Sources, 20, 200)
	change.Tools = uniqueCultivationValues(change.Tools, 20, 120)
	change.Selected, change.Verified, change.ValidationErrors = true, false, nil
	if change.Target == CultivationTargetRole {
		change.Before, change.SkillID = configuration.Instructions, ""
	} else if change.SkillID != "" && !hasSkillCapability(configuration.Capabilities, change.SkillID) {
		change.SkillID = ""
	}
	return change, nil
}

// mergeCultivationChanges 保留用户已编辑或未采用的待办，只追加新的候选。
func mergeCultivationChanges(existing, planned []CultivationChange) []CultivationChange {
	out := append([]CultivationChange(nil), existing...)
	byID, byTitle := map[string]int{}, map[string]int{}
	for i := range out {
		byID[out[i].ID] = i
		byTitle[out[i].Target+"\x00"+out[i].Title] = i
	}
	for _, change := range planned {
		if at, ok := byID[change.ID]; ok {
			out[at].Before, out[at].Sources = change.Before, change.Sources
			continue
		}
		if _, ok := byTitle[change.Target+"\x00"+change.Title]; ok {
			continue
		}
		out = append(out, change)
		byID[change.ID] = len(out) - 1
		byTitle[change.Target+"\x00"+change.Title] = len(out) - 1
	}
	return out
}

// verifyCultivationChange 只做格式、基础配置和可确认的依赖检查；不声称质量或试跑结果。
// tools 仅为来源记录，不在这里检查 MCP 是否存在。
func (s *Service) verifyCultivationChange(ctx context.Context, p iam.Principal, scope ExecutionScope, change CultivationChange, configuration Configuration) []string {
	out := []string{}
	if strings.TrimSpace(change.Title) == "" || utf8.RuneCountInString(change.Title) > 120 {
		out = append(out, "title_invalid")
	}
	if !validCultivationText(change.After) {
		out = append(out, "content_invalid")
	}
	if strings.Count(change.After, "```")%2 != 0 {
		out = append(out, "markdown_fence_unclosed")
	}
	out = append(out, s.verifyCultivationTarget(ctx, p, scope, change, configuration)...)
	if len(change.Tools) > 20 || len(change.Sources) > 20 {
		out = append(out, "reference_limit")
	}
	return out
}

// verifyCultivationTarget 只核对目标类型、角色内容变化和 Skill 依赖是否仍可用。
// 引入 Skill 引用会真实查询能力注册表；取消引用只核对当前配置仍绑定该 Skill。
func (s *Service) verifyCultivationTarget(ctx context.Context, p iam.Principal, scope ExecutionScope, change CultivationChange, configuration Configuration) []string {
	if change.Target == CultivationTargetRole {
		if change.After == change.Before {
			return []string{"content_unchanged"}
		}
		return nil
	}
	if change.Target != CultivationTargetSkill {
		return []string{"target_invalid"}
	}
	if change.Skill != nil {
		return s.verifyCultivationSkillReference(ctx, p, scope, change, configuration)
	}
	if change.SkillID != "" && !hasSkillCapability(configuration.Capabilities, change.SkillID) {
		return []string{"skill_unavailable"}
	}
	return nil
}

// verifyCultivationSkillReference 区分“引用不可用”和“依赖服务不可用”两种稳定原因。
func (s *Service) verifyCultivationSkillReference(ctx context.Context, p iam.Principal, scope ExecutionScope, change CultivationChange, configuration Configuration) []string {
	if change.Remove {
		if !hasSkillReference(configuration.Capabilities, *change.Skill) {
			return []string{"skill_unavailable"}
		}
		return nil
	}
	if s.skillResolver == nil {
		return []string{"skill_dependency_unavailable"}
	}
	available, err := s.skillResolver.ResolveCultivationSkill(ctx, p, scope, *change.Skill)
	if err != nil {
		return []string{"skill_dependency_unavailable"}
	}
	if !available {
		return []string{"skill_unavailable"}
	}
	return nil
}

// rebaseCultivationChanges 在员工配置已前进时把旧草稿重新落到新基线。
// 旧建议的 before 和校验结论只对旧配置成立，必须重算并清除，不能让已检查建议覆盖外部变更。
func rebaseCultivationChanges(current *Cultivation, configuration Configuration, employeeRevision uint64) {
	if current.BaseEmployeeRevision == employeeRevision {
		return
	}
	for i := range current.Changes {
		change := &current.Changes[i]
		if change.Target == CultivationTargetRole {
			change.Before = configuration.Instructions
		} else if change.Remove && change.Skill != nil {
			if bound, ok := boundSkillReference(configuration.Capabilities, *change.Skill); ok {
				change.Before = skillRefLabel(bound)
			}
		}
		resetCultivationVerification(change)
	}
	current.BaseEmployeeRevision = employeeRevision
}

// boundSkillReference 返回当前配置中与建议引用同 kind + name 的绑定。
func boundSkillReference(refs []CapabilityRef, ref CapabilityRef) (CapabilityRef, bool) {
	for _, value := range refs {
		if value.Kind == ref.Kind && value.Name == ref.Name {
			return value, true
		}
	}
	return CapabilityRef{}, false
}

func hasSkillReference(refs []CapabilityRef, ref CapabilityRef) bool {
	_, ok := boundSkillReference(refs, ref)
	return ok
}

func hasSkillCapability(refs []CapabilityRef, id string) bool {
	for _, ref := range refs {
		if ref.Kind == "skill" && (ref.Name == id || ref.AssetID == id) {
			return true
		}
	}
	return false
}

func uniqueCultivationValues(values []string, limit, maxLength int) []string {
	seen, out := map[string]bool{}, []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || len(value) > maxLength || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if len(out) == limit {
			break
		}
	}
	return out
}
