package employeelearning

import (
	"context"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// Automatic 先按权限范围隔离，再由模型区分方法与职责。Root 和专业员工使用同一证据门槛。
// 模型不能将尚未真实采用的方法升级；职责另需至少两种方法及三个独立受检工作。
func (s *Service) Automatic(ctx context.Context, p iam.Principal, emp string) ([]Formation, error) {
	values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: emp, State: "active", Kind: "method"}, false)
	if err != nil {
		return nil, err
	}
	groups := map[string][]StoredExperience{}
	works := map[string]map[string]bool{}
	for _, v := range values {
		x := v.Experience
		if len(v.ValidationWorks) == 0 || privatePublicationSource(x) || !x.Generalized {
			continue
		}
		successful, err := s.successfulWorks(ctx, p, v)
		if err != nil {
			return nil, err
		}
		if len(successful) < s.cfg.AutomaticSkillMinWorks {
			continue
		}
		key := stable(x.WorkspaceID, x.ProjectID)
		groups[key] = append(groups[key], v)
		works[experienceKey(x)] = successful
	}
	keys := []string{}
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := []Formation{}
	for _, key := range keys {
		values := groups[key]
		scope := employee.ExecutionScope{WorkspaceID: values[0].Experience.WorkspaceID, ProjectID: values[0].Experience.ProjectID}
		current, err := s.cfg.Employees.Get(ctx, p, emp, scope)
		if err != nil {
			return nil, err
		}
		if current.Lifecycle != employee.Active {
			continue
		}
		req := PlanningRequest{WorkspaceID: scope.WorkspaceID, Intent: "从已经反复成功的方法识别独立工作职责，优先完善可承接职责的现有员工；只有一种方法时形成 Skill。", Automatic: true}
		byKey := map[string]employee.Experience{}
		for _, v := range values {
			x := v.Experience
			k := experienceKey(x)
			workIDs := []string{}
			for work := range works[k] {
				workIDs = append(workIDs, work)
			}
			sort.Strings(workIDs)
			req.Candidates = append(req.Candidates, PlanningCandidate{Key: k, Experience: x, SuccessfulWorkIDs: workIDs})
			byKey[k] = x
		}
		req.Employees, err = s.planningEmployees(ctx, p, scope.WorkspaceID, scope.ProjectID)
		if err != nil {
			return nil, err
		}
		plans := []FormationPlan{}
		if s.cfg.Planner != nil {
			plans, err = s.automaticPlans(ctx, p, emp, key, req)
			if err != nil {
				return nil, err
			}
		} else {
			// 无语义能力时只允许已证明的单方法 Skill，绝不按项目猜测职责关系。
			for _, x := range req.Candidates {
				plans = append(plans, FormationPlan{Name: x.Experience.Title, Responsibility: x.Experience.Title, ExperienceKeys: []string{x.Key}, MethodGroups: [][]string{{x.Key}}, OutputKind: "skill"})
			}
		}
		for _, plan := range plans {
			union := map[string]bool{}
			ids := []string{}
			for _, k := range plan.ExperienceKeys {
				ids = append(ids, byKey[k].ID)
				for work := range works[k] {
					union[work] = true
				}
			}
			if plan.OutputKind == "employee" && plan.ExistingEmployeeID == "" && (len(plan.MethodGroups) < 2 || len(union) < s.cfg.AutomaticRoleMinWorks) {
				// 方法已成熟而职责未成熟时逐方法形成，不能把不同方法捆成单个 Skill。
				for _, method := range plan.MethodGroups {
					x := byKey[method[0]]
					single := FormationPlan{Name: x.Title, Responsibility: x.Title, ExperienceKeys: method, MethodGroups: [][]string{method}, OutputKind: "skill"}
					formed, e := s.automaticPlan(ctx, p, emp, scope, single, byKey)
					if e != nil {
						return nil, e
					}
					out = append(out, formed)
				}
				continue
			}
			if plan.OutputKind == "skill" && len(plan.MethodGroups) != 1 {
				return nil, employee.ErrInvalid
			}
			formed, e := s.automaticPlan(ctx, p, emp, scope, plan, byKey)
			if e != nil {
				return nil, e
			}
			out = append(out, formed)
		}
	}
	return out, nil
}
func (s *Service) automaticPlan(ctx context.Context, p iam.Principal, emp string, scope employee.ExecutionScope, plan FormationPlan, byKey map[string]employee.Experience) (Formation, error) {
	ids := []string{}
	versions := []string{}
	for _, key := range plan.ExperienceKeys {
		x := byKey[key]
		ids = append(ids, x.ID)
		versions = append(versions, key)
	}
	sort.Strings(ids)
	sort.Strings(versions)
	// 重复观察新增工作不创建相同方法的第二套资产；修订通过显式培养/完善路径处理。
	q := FormRequest{EmployeeID: emp, WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, Name: plan.Name, Intent: plan.Responsibility, ExperienceIDs: ids, Automatic: true, OutputKind: plan.OutputKind, Plan: &plan}
	key := "automatic-" + stable(emp, scope.WorkspaceID, scope.ProjectID, plan.OutputKind, strings.Join(versions, "\x00"))
	id := stable(p.SubjectID, "formation", key)
	if prior, err := s.Formation(ctx, p, emp, id); err == nil {
		if supportedFormationScope(prior.AssetScope) {
			return prior, nil
		}
		key = "automatic-workspace-" + stable(key)
	}
	return s.Form(ctx, p, key, q)
}
func (s *Service) successfulWorks(ctx context.Context, p iam.Principal, v StoredExperience) (map[string]bool, error) {
	if v.Experience.Executable != nil {
		return s.diagnosticSuccessfulWorks(ctx, p, v)
	}
	out := map[string]bool{}
	for _, source := range v.Sources {
		evidence, err := s.cfg.Sources.Resolve(ctx, p, source)
		if err != nil {
			return nil, err
		}
		if source.DiagnosticExecutionID != "" {
			continue
		}
		if evidence.WorkID != "" && evidence.Outcome == "success" && evidence.TestsExecuted {
			out[evidence.WorkID] = true
		}
	}
	return out, nil
}
