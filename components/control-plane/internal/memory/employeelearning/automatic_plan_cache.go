package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type automaticPlanRecord struct {
	Fingerprint string          `json:"fingerprint"`
	State       string          `json:"state"`
	Attempts    int             `json:"attempts"`
	NextAttempt time.Time       `json:"nextAttempt"`
	Plans       []FormationPlan `json:"plans,omitempty"`
}

// 后台高频扫描只在受权候选/验证来源或员工目录变化时调用模型。
// claim 先持久化，进程重启保留单次分析租约与指数退避；同一输入最多尝试五次。
func (s *Service) automaticPlans(ctx context.Context, p iam.Principal, emp, key string, req PlanningRequest) ([]FormationPlan, error) {
	raw, err := json.Marshal(stablePlanningInput(req))
	if err != nil {
		return nil, err
	}
	fingerprint := stable(string(raw))
	rows, err := s.list(ctx, p, emp, "automatic-plans")
	if err != nil {
		return nil, err
	}
	id := stable("automatic-plan", key)
	var revision uint64
	var record automaticPlanRecord
	for _, row := range rows {
		if row.ID == id {
			revision = row.Revision
			if json.Unmarshal([]byte(row.Content), &record) != nil {
				return nil, employee.ErrUnavailable
			}
			break
		}
	}
	if record.Fingerprint == fingerprint {
		if record.State == "ready" {
			return record.Plans, nil
		}
		if record.State == "credentials_required" {
			if err := s.checkPersonalCredential(ctx, p, req.WorkspaceID); err != nil {
				return nil, err
			}
			record.Attempts = 0
		}
		if record.Attempts >= 5 || record.NextAttempt.After(s.cfg.Now()) {
			return nil, nil
		}
	} else {
		record = automaticPlanRecord{Fingerprint: fingerprint}
	}
	record.State = "planning"
	record.Attempts++
	record.NextAttempt = s.cfg.Now().Add(2 * time.Minute)
	claim, err := s.save(ctx, p, emp, "automatic-plans", id, "自动培养规划", "claim-"+fingerprint+"-"+time.Now().UTC().Format(time.RFC3339Nano), revision, record)
	if errors.Is(err, employee.ErrRevisionConflict) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	bounded, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	plans, planErr := s.plan(bounded, p, req)
	record.State = "ready"
	record.Plans = plans
	record.NextAttempt = time.Time{}
	if planErr != nil {
		record.State = "failed"
		record.NextAttempt = s.cfg.Now().Add(30 * time.Second * time.Duration(1<<min(record.Attempts-1, 5)))
		if errors.Is(planErr, employee.ErrPersonalCredentialRequired) {
			record.State = "credentials_required"
			record.NextAttempt = time.Time{}
		}
	}
	// 调用取消也要保存退避；使用独立短预算而非丢失失败状态后马上重试模型。
	persist, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	_, saveErr := s.save(persist, p, emp, "automatic-plans", id, "自动培养规划", "result-"+fingerprint+"-"+time.Now().UTC().Format(time.RFC3339Nano), claim.Revision, record)
	if planErr != nil || saveErr != nil {
		return nil, errors.Join(planErr, saveErr)
	}
	return plans, nil
}

func (s *Service) checkPersonalCredential(ctx context.Context, p iam.Principal, workspaceID string) error {
	checker, ok := s.cfg.Planner.(interface {
		CheckPersonalCredential(context.Context, iam.Principal) error
	})
	if !ok {
		return employee.ErrPersonalCredentialRequired
	}
	if workspaceID != "" {
		ctx = llmgateway.WithWorkspaceModelScope(ctx, workspaceID)
	}
	return checker.CheckPersonalCredential(ctx, p)
}

// 更新时间不是语义输入；目录/候选顺序变化也不应产生新的付费分析。
func stablePlanningInput(req PlanningRequest) PlanningRequest {
	req.Candidates = append([]PlanningCandidate(nil), req.Candidates...)
	for i := range req.Candidates {
		req.Candidates[i].Experience.UpdatedAt = time.Time{}
	}
	sort.Slice(req.Candidates, func(i, j int) bool { return req.Candidates[i].Key < req.Candidates[j].Key })
	req.Employees = append([]employee.View(nil), req.Employees...)
	for i := range req.Employees {
		x := &req.Employees[i]
		x.CreatedAt = time.Time{}
		x.UpdatedAt = time.Time{}

	}
	sort.Slice(req.Employees, func(i, j int) bool { return req.Employees[i].EmployeeID < req.Employees[j].EmployeeID })
	return req
}
