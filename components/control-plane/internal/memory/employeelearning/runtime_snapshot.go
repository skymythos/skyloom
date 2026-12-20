package employeelearning

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// RuntimeSnapshot 在 PostgreSQL 中保留实际执行输入，不参与后续记忆检索。
type RuntimeSnapshot struct {
	InvocationID string                  `json:"invocationId"`
	EmployeeID   string                  `json:"employeeId"`
	WorkID       string                  `json:"workId"`
	InputSHA256  string                  `json:"inputSha256"`
	Sources      []api.InstructionSource `json:"sources"`
}

func (s *Service) FreezeRuntimeSnapshot(ctx context.Context, p iam.Principal, v RuntimeSnapshot) error {
	if v.InvocationID == "" || v.WorkID == "" || v.InputSHA256 == "" {
		return employee.ErrInvalid
	}
	if err := s.access(ctx, p, v.EmployeeID, ""); err != nil {
		return err
	}
	_, err := s.save(ctx, p, v.EmployeeID, "runtime-snapshots", stable(v.InvocationID), "员工执行冻结上下文", v.InvocationID, 0, v)
	return err
}
func (s *Service) RuntimeSnapshot(ctx context.Context, p iam.Principal, emp, invocation string) (RuntimeSnapshot, error) {
	if err := s.access(ctx, p, emp, ""); err != nil {
		return RuntimeSnapshot{}, err
	}
	items, err := s.list(ctx, p, emp, "runtime-snapshots")
	if err != nil {
		return RuntimeSnapshot{}, err
	}
	var v api.ProjectMemory
	for _, item := range items {
		if item.ID == stable(invocation) {
			v = item
			break
		}
	}
	if v.ID == "" {
		return RuntimeSnapshot{}, employee.ErrNotFound
	}
	var out RuntimeSnapshot
	if json.Unmarshal([]byte(v.Content), &out) != nil {
		return out, employee.ErrUnavailable
	}
	if out.EmployeeID != emp || out.InvocationID != invocation {
		return out, employee.ErrForbidden
	}
	return out, nil
}

// recordValidationInput 保存实际召回或核验应用所引用的确切输入，不参与管理历史或后续召回。
func (s *Service) recordValidationInput(ctx context.Context, p iam.Principal, emp string, value StoredExperience) error {
	value.persisted = nil
	id := stable(value.Experience.ID, fmt.Sprint(value.Experience.Revision))
	rows, err := s.list(ctx, p, emp, "validation-inputs")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.ID != id {
			continue
		}
		{
			var prior StoredExperience
			if json.Unmarshal([]byte(row.Content), &prior) != nil {
				return employee.ErrUnavailable
			}
			if executableMethodSemantics(prior.Experience) != executableMethodSemantics(value.Experience) {
				return employee.ErrRevisionConflict
			}
			return nil
		}
	}
	_, err = s.save(ctx, p, emp, "validation-inputs", id, "方法应用输入", id, 0, value)
	return err
}
