package employeelearning

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// MethodDelegation 只记录实际委派意图的版本与输入摘要。仅有此记录尚不证明Applied。
// 执行权威还必须核对原委派输入、成功终态及当前checked交付回执。
type MethodDelegation struct {
	EmployeeID   string `json:"employeeId"`
	EntryID      string `json:"entryId"`
	Revision     uint64 `json:"revision"`
	WorkID       string `json:"workId"`
	TurnID       string `json:"turnId"`
	DelegationID string `json:"delegationId"`
	InputSHA256  string `json:"inputSha256"`
	Source       Source `json:"source"`
}

func (s *Service) PrepareMethod(ctx context.Context, p iam.Principal, emp, entry string, revision uint64, scope employee.ExecutionScope) (employee.Experience, error) {
	values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: emp, EntryID: entry, ExecutionScope: employee.ExecutionScope{AudienceKind: scope.AudienceKind, AudienceID: scope.AudienceID}}, false)
	if err != nil {
		return employee.Experience{}, err
	}
	if len(values) != 1 {
		return employee.Experience{}, employee.ErrNotFound
	}
	v := values[0].Experience
	if v.Revision != revision {
		return v, employee.ErrRevisionConflict
	}
	if v.Kind != "method" || v.State != "candidate" && v.State != "active" {
		return v, employee.ErrNotReady
	}
	if !v.Generalized && (v.WorkspaceID != "" && v.WorkspaceID != scope.WorkspaceID || v.ProjectID != "" && v.ProjectID != scope.ProjectID) {
		if !projectNeutralMethod(v, values[0].Sources, Source{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}) {
			return v, employee.ErrForbidden
		}
	}
	return v, nil
}
func (s *Service) RecordMethodDelegation(ctx context.Context, p iam.Principal, v MethodDelegation) error {
	if v.WorkID == "" || v.DelegationID == "" || v.TurnID == "" || v.InputSHA256 == "" {
		return employee.ErrInvalid
	}
	if _, err := s.PrepareMethod(ctx, p, v.EmployeeID, v.EntryID, v.Revision, employee.ExecutionScope{WorkspaceID: v.Source.WorkspaceID, ProjectID: v.Source.ProjectID, AudienceKind: v.Source.AudienceKind, AudienceID: v.Source.AudienceID}); err != nil {
		return err
	}
	id := stable(v.WorkID, v.DelegationID)
	_, err := s.save(ctx, p, v.EmployeeID, "method-delegations", id, "方法实际委派", id, 0, v)
	return err
}
func (s *Service) MethodDelegations(ctx context.Context, p iam.Principal, emp, work, turn, entry string, revision uint64) ([]MethodDelegation, error) {
	if err := s.access(ctx, p, emp, ""); err != nil {
		return nil, err
	}
	items, err := s.list(ctx, p, emp, "method-delegations")
	if err != nil {
		return nil, err
	}
	out := []MethodDelegation{}
	for _, item := range items {
		var v MethodDelegation
		if json.Unmarshal([]byte(item.Content), &v) != nil {
			return nil, employee.ErrUnavailable
		}
		if v.EmployeeID != emp {
			return nil, employee.ErrForbidden
		}
		if v.WorkID == work && (turn == "" || v.TurnID == turn) && v.EntryID == entry && v.Revision == revision {
			out = append(out, v)
		}
	}
	return out, nil
}
