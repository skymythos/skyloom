package employee

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/avatar"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	"github.com/google/uuid"
)

type Config struct {
	// RootInstructions 从真实运行时注入基础规则，不在员工领域伪造内置指令。
	RootInstructions string
	Store            Store
	Roles            TemplateResolver
	Readiness        ReadinessResolver
	Preparer         ExecutionPreparer
	Cultivation      CultivationCommandStore
	Planner          CultivationPlanner
	Materials        CultivationMaterialReader
	SkillPublisher   CultivationSkillPublisher
	SkillResolver    CultivationSkillResolver
	Previewer        Previewer
	Feedback         FeedbackStore
	FeedbackRecords  FeedbackWorkRecordReader
	SharePublisher   SharePublisher
	LearningCopier   LearningCopier
	Now              func() time.Time
}
type Service struct {
	rootInstructions string
	store            Store
	roles            TemplateResolver
	readiness        ReadinessResolver
	preparer         ExecutionPreparer
	cultivation      CultivationCommandStore
	planner          CultivationPlanner
	materials        CultivationMaterialReader
	skillPublisher   CultivationSkillPublisher
	skillResolver    CultivationSkillResolver
	previewer        Previewer
	feedback         FeedbackStore
	feedbackRecords  FeedbackWorkRecordReader
	sharePublisher   SharePublisher
	learningCopier   LearningCopier
	now              func() time.Time
}

func New(c Config) *Service {
	if c.Now == nil {
		c.Now = time.Now
	}
	return &Service{rootInstructions: c.RootInstructions, store: c.Store, roles: c.Roles, readiness: c.Readiness, preparer: c.Preparer, cultivation: c.Cultivation, planner: c.Planner, materials: c.Materials, skillPublisher: c.SkillPublisher, skillResolver: c.SkillResolver, previewer: c.Previewer, feedback: c.Feedback, feedbackRecords: c.FeedbackRecords, sharePublisher: c.SharePublisher, learningCopier: c.LearningCopier, now: c.Now}
}

// EnsureRoot 按 owner 幂等创建唯一 Root；并发请求与不同进程靠存储事务和唯一索引收敛。
func (s *Service) EnsureRoot(ctx context.Context, p iam.Principal) (Instance, error) {
	if err := s.access(p, ExecutionScope{}); err != nil {
		return Instance{}, err
	}
	var result Instance
	err := s.store.Transaction(ctx, p.SubjectID, func(tx Transaction) error {
		found, err := tx.FindRoot()
		if err == nil {
			result = found
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		now := s.now().UTC()
		result = Instance{EmployeeID: uuid.NewString(), OwnerUserID: p.SubjectID, Kind: Root, DisplayName: "SkyBot", Lifecycle: Active, Revision: 1, CreatedAt: now, UpdatedAt: now}
		return tx.Save(result)
	})
	return result, err
}
func (s *Service) Hire(ctx context.Context, p iam.Principal, key string, r HireRequest) (View, error) {
	return s.hire(ctx, p, key, r, "", "")
}

// HireFormed 仅供可信形成协调端口调用；同 cluster/generation 跨重试保持同 EmployeeID。
func (s *Service) HireFormed(ctx context.Context, p iam.Principal, key string, r HireRequest, formationKey, formationRef string) (View, error) {
	if strings.TrimSpace(formationKey) == "" || strings.TrimSpace(formationRef) == "" {
		return View{}, ErrInvalid
	}
	return s.hire(ctx, p, key, r, formationKey, formationRef)
}
func (s *Service) hire(ctx context.Context, p iam.Principal, key string, r HireRequest, formationKey, formationRef string) (View, error) {
	if err := s.access(p, r.ExecutionScope); err != nil {
		return View{}, err
	}
	if s.roles == nil || strings.TrimSpace(r.TemplateID) == "" {
		return View{}, ErrInvalid
	}
	role, err := s.roles.ResolveTemplate(ctx, p, r.TemplateID, r.ExecutionScope)
	if err != nil {
		return View{}, err
	}
	name := strings.TrimSpace(r.DisplayName)
	if name == "" {
		name = role.DisplayName
	}
	configuration := role.Configuration
	if err := validateConfiguration(name, configuration); err != nil {
		return View{}, err
	}
	input := struct {
		Request                    HireRequest
		FormationKey, FormationRef string
	}{r, formationKey, formationRef}
	result, err := s.command(ctx, p, key, "hire", input, func(tx Transaction) (Instance, error) {
		if formationKey != "" {
			found, e := tx.FindFormation(formationKey)
			if e == nil {
				if found.TemplateID != r.TemplateID || found.FormationRef != formationRef {
					return Instance{}, ErrIdempotencyConflict
				}
				return found, nil
			}
			if !errors.Is(e, ErrNotFound) {
				return Instance{}, e
			}
		}
		now := s.now().UTC()
		result := Instance{EmployeeID: uuid.NewString(), OwnerUserID: p.SubjectID, Kind: Professional, DisplayName: name, AvatarPreset: roleAvatarPreset(role), Lifecycle: Active, Revision: 1, Configuration: &configuration, TemplateID: r.TemplateID, FormationRef: formationRef, FormationKey: formationKey, AuthorUserID: p.SubjectID, LastEditorUserID: p.SubjectID, ReadOnly: formationKey == "", SourceAssetID: role.TemplateID, SourceVersion: role.SourceVersion, SourceWorkspaceID: role.SourceWorkspaceID, CreatedAt: now, UpdatedAt: now}
		if formationKey != "" {
			// 形成员工由用户自己的真实经验培养，可继续维护；直接雇佣保持只读。
			result.AuthoringWorkspaceID = r.WorkspaceID
			result.ReadOnly = false
		}
		return result, tx.Save(result)
	})
	if err != nil {
		return View{}, err
	}
	return s.Get(ctx, p, result.EmployeeID, r.ExecutionScope)
}

func (s *Service) Retire(ctx context.Context, p iam.Principal, key string, r LifecycleRequest) (Instance, error) {
	return s.lifecycle(ctx, p, key, "retire", r, Retired)
}
func (s *Service) Restore(ctx context.Context, p iam.Principal, key string, r LifecycleRequest) (Instance, error) {
	return s.lifecycle(ctx, p, key, "restore", r, Active)
}
func (s *Service) lifecycle(ctx context.Context, p iam.Principal, key, action string, r LifecycleRequest, state Lifecycle) (Instance, error) {
	if err := s.access(p, ExecutionScope{}); err != nil {
		return Instance{}, err
	}
	if r.ExpectedRevision == 0 {
		return Instance{}, ErrInvalid
	}
	current, err := s.getVisible(ctx, p, r.EmployeeID)
	if err != nil {
		return Instance{}, err
	}
	delScope := iam.DeleteScopeFor(ctx, "")
	if current.OwnerUserID != p.SubjectID && delScope != iam.DeleteScopeAny {
		return Instance{}, ErrForbidden
	}
	return s.commandAs(ctx, p, current.OwnerUserID, key, action, r, func(tx Transaction) (Instance, error) {
		v, e := tx.Get(r.EmployeeID)
		if e != nil {
			return Instance{}, e
		}
		if v.Kind == Root {
			return Instance{}, ErrInvalid
		}
		if v.OwnerUserID != p.SubjectID && delScope != iam.DeleteScopeAny {
			return Instance{}, ErrForbidden
		}
		if v.Revision != r.ExpectedRevision {
			return Instance{}, ErrRevisionConflict
		}
		v.Lifecycle = state
		v.Revision++
		v.LastEditorUserID = p.SubjectID
		v.UpdatedAt = s.now().UTC()
		return v, tx.Save(v)
	})
}
func (s *Service) Get(ctx context.Context, p iam.Principal, id string, scope ExecutionScope) (View, error) {
	if err := s.access(p, scope); err != nil {
		return View{}, err
	}
	v, err := s.getVisible(ctx, p, id)
	if err != nil {
		return View{}, err
	}
	return s.project(ctx, p, v, scope)
}

// getVisible 优先使用共享可见读取；只实现旧 Store 的测试替身保持 owner 语义。
func (s *Service) getVisible(ctx context.Context, p iam.Principal, id string) (Instance, error) {
	if store, ok := s.store.(VisibleStore); ok {
		return store.GetVisible(ctx, p.SubjectID, visibleWorkspaces(p), id)
	}
	return s.store.Get(ctx, p.SubjectID, id)
}

// visibleWorkspaces 只取真实成员或静态授权的工作区；平台管理员不会自动看到全部员工。
func visibleWorkspaces(p iam.Principal) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range p.WorkspaceIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, membership := range p.Memberships {
		if membership.WorkspaceID != "" && !seen[membership.WorkspaceID] {
			seen[membership.WorkspaceID] = true
			out = append(out, membership.WorkspaceID)
		}
	}
	return out
}

// canMaintain 在 owner 之外只允许归属 Workspace 的写成员维护定义；只读实例永远拒绝。
func canMaintain(p iam.Principal, v Instance) bool {
	if v.ReadOnly || v.Kind != Professional || v.Lifecycle != Active {
		return false
	}
	if v.OwnerUserID == p.SubjectID {
		return true
	}
	return v.AuthoringWorkspaceID != "" && p.CanWriteWorkspace(v.AuthoringWorkspaceID)
}

// PrepareExecution 在明确使用本人员工时补齐缺失配置；既有配置、撤权或退休状态不被修复覆盖。
// 雇佣目录先提交幂等回执，准备失败后重试仍使用同一 EmployeeID。
func (s *Service) PrepareExecution(ctx context.Context, p iam.Principal, id string, scope ExecutionScope) (View, error) {
	view, err := s.Get(ctx, p, id, scope)
	if err != nil {
		return View{}, err
	}
	return s.prepare(ctx, p, view, scope)
}

func (s *Service) prepare(ctx context.Context, p iam.Principal, view View, scope ExecutionScope) (View, error) {
	if view.Kind != Professional || view.Lifecycle != Active || s.preparer == nil || scope.WorkspaceID == "" {
		return view, nil
	}
	readiness, err := s.preparer.PrepareExecution(ctx, p, view.Instance, scope)
	if err != nil {
		return View{}, err
	}
	current, err := s.Get(ctx, p, view.EmployeeID, scope)
	if err != nil {
		return View{}, err
	}
	if current.Revision != view.Revision {
		return View{}, ErrRevisionConflict
	}
	current.Readiness = readiness
	return current, nil
}
func (s *Service) List(ctx context.Context, p iam.Principal, r ListRequest) (Page, error) {
	if err := s.access(p, r.ExecutionScope); err != nil {
		return Page{}, err
	}
	if r.Page == 0 {
		r.Page = 1
	}
	if r.Size == 0 {
		r.Size = 20
	}
	if r.Kind != "" && r.Kind != Root && r.Kind != Professional {
		return Page{}, ErrInvalid
	}
	if r.Page < 1 || r.Size < 1 || r.Size > 100 || (r.Lifecycle != "" && r.Lifecycle != Active && r.Lifecycle != Retired) {
		return Page{}, ErrInvalid
	}
	if _, err := s.EnsureRoot(ctx, p); err != nil {
		return Page{}, err
	}
	items, total, err := s.visibleList(ctx, p, r)
	if err != nil {
		return Page{}, err
	}
	result := Page{Items: make([]View, 0, len(items)), Total: total}
	for _, v := range items {
		view, e := s.project(ctx, p, v, r.ExecutionScope)
		if e != nil {
			return Page{}, e
		}
		result.Items = append(result.Items, view)
	}
	return result, nil
}

func (s *Service) visibleList(ctx context.Context, p iam.Principal, r ListRequest) ([]Instance, int, error) {
	if store, ok := s.store.(VisibleStore); ok {
		return store.ListVisible(ctx, p.SubjectID, visibleWorkspaces(p), r)
	}
	return s.store.List(ctx, p.SubjectID, r)
}

// Candidates 返回本人当前真实可执行的专业实例。
// 目录可见共享定义，个人执行配置仍按 owner 隔离，因此候选查询先限定本人。
// 例如只有他人共享定义时返回空集合；本人雇佣并就绪后返回本人的独立实例。
func (s *Service) Candidates(ctx context.Context, p iam.Principal, scope ExecutionScope) ([]View, error) {
	if err := s.access(p, scope); err != nil {
		return nil, err
	}
	if _, err := s.EnsureRoot(ctx, p); err != nil {
		return nil, err
	}
	out := []View{}
	for page := 1; ; page++ {
		items, total, e := s.store.List(ctx, p.SubjectID, ListRequest{ExecutionScope: scope, Page: page, Size: 100, Lifecycle: Active, Kind: Professional})
		if e != nil {
			return nil, e
		}
		for _, instance := range items {
			v, e := s.project(ctx, p, instance, scope)
			if e != nil {
				return nil, e
			}
			v, e = s.prepare(ctx, p, v, scope)
			if e != nil {
				return nil, e
			}
			if v.Readiness.State == Ready {
				out = append(out, v)
			}
		}
		if page >= (total+99)/100 {
			return out, nil
		}
	}
}
func (s *Service) access(p iam.Principal, scope ExecutionScope) error {
	if strings.TrimSpace(p.SubjectID) == "" || p.IsService() {
		return ErrForbidden
	}
	if s == nil || s.store == nil {
		return ErrUnavailable
	}
	if scope.WorkspaceID != "" && !p.CanAccessWorkspace(scope.WorkspaceID) {
		return ErrForbidden
	}
	if scope.ProjectID != "" && scope.WorkspaceID == "" {
		return ErrInvalid
	}
	if scope.AudienceKind != "" && scope.AudienceKind != "personal" && scope.AudienceKind != "group" {
		return ErrInvalid
	}
	if scope.AudienceKind == "group" && scope.AudienceID == "" {
		return ErrInvalid
	}
	return nil
}
func (s *Service) project(ctx context.Context, p iam.Principal, v Instance, scope ExecutionScope) (View, error) {
	result := View{Instance: v, Readiness: Readiness{State: Unavailable, Reasons: []string{"capability_check_unavailable"}}}
	if v.Configuration != nil {
		result.AgentAuthorUserID = v.OwnerUserID
		result.CanMaintain = canMaintain(p, v)
		result.CanTrain = result.CanMaintain
		result.CanCopy = v.Kind == Professional && v.Lifecycle == Active &&
			(v.OwnerUserID == p.SubjectID || v.AuthoringWorkspaceID != "" && p.CanAccessWorkspace(v.AuthoringWorkspaceID))
		result.ShareUpdateAvailable = v.ShareAssetID != "" && v.ShareEmployeeRevision != 0 && v.ShareEmployeeRevision != v.Revision
		result.Responsibility = v.Configuration.Responsibility
	}
	if v.Lifecycle != Active {
		result.Readiness = Readiness{State: Blocked, Reasons: []string{"employee_retired"}}
		return result, nil
	}
	if s.readiness == nil {
		return result, nil
	}
	readiness, err := s.readiness.CheckReadiness(ctx, p, v, scope)
	if err != nil {
		return View{}, err
	}
	switch readiness.State {
	case Ready, Preparing, Blocked, Unavailable:
	default:
		return View{}, ErrUnavailable
	}
	if readiness.Reasons == nil {
		readiness.Reasons = []string{}
	}
	result.Readiness = readiness
	return result, nil
}
func (s *Service) command(ctx context.Context, p iam.Principal, key, action string, input any, run func(Transaction) (Instance, error)) (Instance, error) {
	return s.commandFor(ctx, p, p.SubjectID, key, action, "", input, run)
}

// commandAs 以员工 owner 作为事务锁键，供 Workspace 成员维护他人创建的共享定义。
// 调用者参与指纹，避免不同成员复用同一幂等键时读到彼此的结果。
func (s *Service) commandAs(ctx context.Context, p iam.Principal, lockOwner, key, action string, input any, run func(Transaction) (Instance, error)) (Instance, error) {
	return s.commandFor(ctx, p, lockOwner, key, action, p.SubjectID, input, run)
}

func (s *Service) commandFor(ctx context.Context, p iam.Principal, lockOwner, key, action, salt string, input any, run func(Transaction) (Instance, error)) (Instance, error) {
	if strings.TrimSpace(key) == "" || len(key) > 200 {
		return Instance{}, ErrInvalid
	}
	payload := input
	if salt != "" {
		payload = struct {
			Caller string
			Input  any
		}{salt, input}
	}
	raw, e := json.Marshal(payload)
	if e != nil {
		return Instance{}, e
	}
	hash := sha256.Sum256(raw)
	fingerprint := hex.EncodeToString(hash[:])
	var result Instance
	e = s.store.Transaction(ctx, lockOwner, func(tx Transaction) error {
		receipt, err := tx.Receipt(key)
		if err == nil {
			if receipt.Action != action || receipt.Fingerprint != fingerprint {
				return ErrIdempotencyConflict
			}
			result = receipt.Result
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		result, err = run(tx)
		if err != nil {
			return err
		}
		return tx.SaveReceipt(key, CommandReceipt{Action: action, Fingerprint: fingerprint, Result: result})
	})
	return result, e
}

// SetAvatar 保存可维护员工的头像；直接雇佣和外部实例保持原定义。
func (s *Service) SetAvatar(ctx context.Context, p iam.Principal, key string, r SetAvatarRequest) (Instance, error) {
	if err := s.access(p, ExecutionScope{}); err != nil {
		return Instance{}, err
	}
	if strings.TrimSpace(r.EmployeeID) == "" || r.ExpectedRevision == 0 || !avatar.ValidPreset(r.AvatarPreset) {
		return Instance{}, ErrInvalid
	}
	current, err := s.getVisible(ctx, p, r.EmployeeID)
	if err != nil {
		return Instance{}, err
	}
	if current.Kind != Professional {
		return Instance{}, ErrInvalid
	}
	if !canMaintain(p, current) {
		return Instance{}, ErrReadOnly
	}
	value, err := s.commandAs(ctx, p, current.OwnerUserID, key, "set-avatar", r, func(tx Transaction) (Instance, error) {
		v, err := tx.Get(r.EmployeeID)
		if err != nil {
			return Instance{}, err
		}
		if v.Revision != r.ExpectedRevision {
			return Instance{}, ErrRevisionConflict
		}
		if !canMaintain(p, v) {
			return Instance{}, ErrReadOnly
		}
		v.AvatarPreset = r.AvatarPreset
		v.Revision++
		v.LastEditorUserID = p.SubjectID
		v.UpdatedAt = s.now().UTC()
		return v, tx.Save(v)
	})
	if err != nil {
		return Instance{}, err
	}
	return s.syncCurrentDefinition(ctx, p, value)
}

// roleAvatarPreset 使用源资产 UUID 作为旧发布版的稳定种子，与前端 FNV-1a/六色顺序一致。
func roleAvatarPreset(role TemplateDescriptor) string {
	return avatar.EffectivePreset(role.AvatarPreset, role.TemplateID)
}
