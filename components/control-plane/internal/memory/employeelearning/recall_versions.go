package employeelearning

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// RecallVersion 精确读取员工自己的历史版本，不按当前状态过滤；调用方必须重新鉴权其每个 Source 后才公开正文。
// found=false 不得回退当前版本，也不得直接公开 Turn 中冻结的旧正文。
func (s *Service) RecallVersion(ctx context.Context, p iam.Principal, emp, id string, revision uint64) (StoredExperience, bool, error) {
	if err := s.access(ctx, p, emp, ""); err != nil {
		return StoredExperience{}, false, err
	}
	for _, kind := range []string{"experience", "validation-inputs"} {
		items, err := s.list(ctx, p, emp, kind)
		if err != nil {
			return StoredExperience{}, false, err
		}
		for _, item := range items {
			var value StoredExperience
			if err = json.Unmarshal([]byte(item.Content), &value); err != nil {
				return StoredExperience{}, false, employee.ErrUnavailable
			}
			if value.Experience.ID == id && value.Experience.Revision == revision {
				current, err := s.revalidateDiagnostic(ctx, p, value)
				return current, err == nil, err
			}
		}
	}
	return StoredExperience{}, false, nil
}

// RecallEvidence 仅供联合投影批量读取自己员工的证据索引；调用方逐来源鉴权且不得公开指纹。
func (s *Service) RecallEvidence(ctx context.Context, p iam.Principal, emp string) ([]Evidence, error) {
	if err := s.access(ctx, p, emp, ""); err != nil {
		return nil, err
	}
	items, err := s.list(ctx, p, emp, "evidence")
	if err != nil {
		return nil, err
	}
	out := []Evidence{}
	for _, item := range items {
		var value Evidence
		if json.Unmarshal([]byte(item.Content), &value) != nil {
			return nil, employee.ErrUnavailable
		}
		if value.EmployeeID != emp {
			return nil, employee.ErrForbidden
		}
		out = append(out, value)
	}
	return out, nil
}
