package employeelearning

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ErrMultipleResponsibilities 表示一次主动目标识别出多个独立职责，需要分别培养。
var ErrMultipleResponsibilities = fmt.Errorf("%w: formation requires one coherent responsibility", employee.ErrInvalid)

// SemanticPlanner 只建议语义关系，不授予权限、不证明验证状态。
// Plan 按独立职责拆组，并优先返回可承接目标的现有专业员工。模型故障必须返回错误。
type SemanticPlanner interface {
	Plan(context.Context, iam.Principal, PlanningRequest) ([]FormationPlan, error)
}

type PlanningCandidate struct {
	SuccessfulWorkIDs []string            `json:"successfulWorkIds,omitempty"`
	Key               string              `json:"key"`
	Experience        employee.Experience `json:"experience"`
}
type PlanningRequest struct {
	NewEmployee bool                `json:"newEmployee,omitempty"`
	WorkspaceID string              `json:"workspaceId"`
	Intent      string              `json:"intent"`
	Automatic   bool                `json:"automatic"`
	Candidates  []PlanningCandidate `json:"candidates"`
	Employees   []employee.View     `json:"employees"`
}

// FormationPlan 固定模型建议的引用。MethodGroups 的每项是同一方法的等价表达，组间是不同方法。
// 一个计划只表达一种职责；ExistingEmployeeID 只能来自受权目录且不能是 Root。
type FormationPlan struct {
	Name               string     `json:"name"`
	Responsibility     string     `json:"responsibility"`
	ExperienceKeys     []string   `json:"experienceKeys"`
	MethodGroups       [][]string `json:"methodGroups"`
	ExistingEmployeeID string     `json:"existingEmployeeId,omitempty"`
	OutputKind         string     `json:"outputKind"`
}

// EmployeeImprover 在固定 Formation.ID 下幂等完善已有员工，保留逐项来源及版本。
// 不替换固定 Role release、不覆盖消费者自己积累的经验。
// MultiSkillPublisher 将独立固定版本 Skill 组合为一个内聚职责 Role。
type MultiSkillPublisher interface {
	RoleWithSkills(context.Context, iam.Principal, Formation, []employee.Experience, []Artifact) (Artifact, error)
}

type EmployeeImprover interface {
	Improve(context.Context, iam.Principal, Formation, []employee.Experience, string) error
}

func experienceKey(x employee.Experience) string { return x.EmployeeID + "/" + x.ID }

func (s *Service) planningEmployees(ctx context.Context, p iam.Principal, ws, project string) ([]employee.View, error) {
	directory, ok := s.cfg.Employees.(interface {
		List(context.Context, iam.Principal, employee.ListRequest) (employee.Page, error)
	})
	if !ok {
		return nil, nil
	}
	out := []employee.View{}
	for page := 1; ; page++ {
		result, err := directory.List(ctx, p, employee.ListRequest{Page: page, Size: 100, Lifecycle: employee.Active, ExecutionScope: employee.ExecutionScope{WorkspaceID: ws, ProjectID: project}})
		if err != nil {
			return nil, err
		}
		for _, x := range result.Items {
			if x.Kind == employee.Professional && x.Lifecycle == employee.Active {
				out = append(out, x)
			}
		}
		if page*100 >= result.Total {
			break
		}
	}
	return out, nil
}

func (s *Service) plan(ctx context.Context, p iam.Principal, req PlanningRequest) ([]FormationPlan, error) {
	if s.cfg.Planner == nil {
		return nil, employee.ErrUnavailable
	}
	plans, err := s.cfg.Planner.Plan(ctx, p, req)
	if err != nil {
		return nil, err
	}
	if len(plans) > 64 {
		return nil, employee.ErrInvalid
	}
	candidates := map[string]bool{}
	for _, x := range req.Candidates {
		candidates[x.Key] = true
	}
	employees := map[string]bool{}
	for _, x := range req.Employees {
		employees[x.EmployeeID] = true
	}
	used := map[string]bool{}
	for i := range plans {
		plan := &plans[i]
		if strings.TrimSpace(plan.Name) == "" || strings.TrimSpace(plan.Responsibility) == "" || len(plan.ExperienceKeys) == 0 || (plan.OutputKind != "skill" && plan.OutputKind != "employee") {
			return nil, employee.ErrInvalid
		}
		if plan.ExistingEmployeeID != "" && (!employees[plan.ExistingEmployeeID] || plan.OutputKind != "employee") {
			return nil, employee.ErrForbidden
		}
		selected := map[string]bool{}
		for _, key := range plan.ExperienceKeys {
			if !candidates[key] || selected[key] || used[key] {
				return nil, employee.ErrInvalid
			}
			selected[key] = true
			used[key] = true
		}
		grouped := map[string]bool{}
		for _, group := range plan.MethodGroups {
			if len(group) == 0 {
				return nil, employee.ErrInvalid
			}
			for _, key := range group {
				if !selected[key] || grouped[key] {
					return nil, employee.ErrInvalid
				}
				grouped[key] = true
			}
			sort.Strings(group)
		}
		if len(grouped) != len(selected) || plan.OutputKind == "skill" && len(plan.MethodGroups) != 1 {
			return nil, employee.ErrInvalid
		}
		sort.Strings(plan.ExperienceKeys)
	}
	return plans, nil
}

// 固定候选后仅选择模型引用，空结果保留 needs_validation；禁止回退成整包混拼。
func (s *Service) planFormation(ctx context.Context, p iam.Principal, f Formation, refs []ExperienceRef) (Formation, error) {
	if f.Plan != nil {
		f.ExperienceRefs = refs
		return f, nil
	}
	if s.cfg.Planner == nil {
		// 旧显式选取记录仍可重放；目标驱动和自动职责分析不能伪装成语义规划。
		if len(f.Request.ExperienceIDs) > 0 && !f.Request.RequireConfirmation {
			f.ExperienceRefs = refs
			return f, nil
		}
		return f, employee.ErrUnavailable
	}
	req := PlanningRequest{WorkspaceID: f.Request.WorkspaceID, Intent: f.Request.Intent, Automatic: f.Automatic, NewEmployee: f.Request.RequireConfirmation && !f.Request.Training}
	byKey := map[string]ExperienceRef{}
	for _, ref := range refs {
		values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: ref.EmployeeID, EntryID: ref.EntryID}, false)
		if err != nil {
			return f, err
		}
		if len(values) != 1 {
			return f, employee.ErrForbidden
		}
		x := values[0].Experience
		key := experienceKey(x)
		req.Candidates = append(req.Candidates, PlanningCandidate{Key: key, Experience: x})
		byKey[key] = ref
	}
	var err error
	req.Employees, err = s.planningEmployees(ctx, p, f.Request.WorkspaceID, f.Request.ProjectID)
	if err != nil {
		return f, err
	}
	if f.Request.Training {
		target, e := s.trainingEmployee(ctx, p, f.Request)
		if e != nil {
			return f, e
		}
		req.Employees = []employee.View{target}
	}
	plans, err := s.plan(ctx, p, req)
	if err != nil {
		return f, err
	}
	if len(plans) == 0 {
		return f, employee.ErrNotReady
	}
	// 一个主动目标只发布一个内聚职责；多职责目标要求分别培养，不能隐式取首项丢掉结果。
	if len(plans) != 1 {
		return f, ErrMultipleResponsibilities
	}
	if f.Request.RequireConfirmation && !f.Request.Training && (plans[0].OutputKind != "employee" || plans[0].ExistingEmployeeID != "") {
		return f, employee.ErrInvalid
	}
	if f.Request.Training {
		plans[0].ExistingEmployeeID = f.EmployeeID
		plans[0].OutputKind = "employee"
		plans[0].Name = req.Employees[0].DisplayName
	}
	f.Plan = &plans[0]
	f.OutputKind = plans[0].OutputKind
	f.ExperienceRefs = nil
	for _, key := range plans[0].ExperienceKeys {
		f.ExperienceRefs = append(f.ExperienceRefs, byKey[key])
	}
	return f, nil
}
