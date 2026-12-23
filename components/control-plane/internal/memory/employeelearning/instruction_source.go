package employeelearning

import (
	"context"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

// RecordInstruction 只供可信聊天消费者使用。用户原话与真实终态引用一起写入经验 CAS，
// 普通 CorrectExperience HTTP 命令不能指定来源、证据或授权范围。
func (s *Service) RecordInstruction(ctx context.Context, p iam.Principal, key string, q employee.CorrectExperienceRequest, source Source) (employee.Experience, error) {
	if key == "" || q.EntryID == "" || q.ExpectedRevision != 0 || strings.TrimSpace(q.Title) == "" || personalmemory.ValidateMemoryContent(q.Title, q.Content) != nil ||
		q.WorkspaceID != source.WorkspaceID || q.ProjectID != source.ProjectID || q.AudienceKind != source.AudienceKind || q.AudienceID != source.AudienceID {
		return employee.Experience{}, employee.ErrInvalid
	}
	if err := s.audience(ctx, p, q.ExecutionScope); err != nil {
		return employee.Experience{}, err
	}
	evidence, err := s.Capture(ctx, p, q.EmployeeID, source)
	if err != nil {
		return employee.Experience{}, err
	}
	resolved, err := s.cfg.Sources.Resolve(ctx, p, source)
	if err != nil {
		return employee.Experience{}, err
	}
	if evidence.Fingerprint != sourceFingerprint(q.EmployeeID, source, resolved) || !strings.Contains(resolved.Text, q.Content) {
		return employee.Experience{}, employee.ErrForbidden
	}
	command := struct {
		Request    employee.CorrectExperienceRequest
		Source     Source
		EvidenceID string
	}{q, source, evidence.ID}
	return s.commitExperience(ctx, p, q.EmployeeID, q.EntryID, "chat-instruction", key, command, 0, q.ExecutionScope, func(v *StoredExperience, _ time.Time) error {
		if v.Experience.ID != "" || v.Excluded {
			return employee.ErrRevisionConflict
		}
		v.Experience = employee.Experience{ID: q.EntryID, EmployeeID: q.EmployeeID, Title: q.Title, Content: q.Content,
			Kind: "instruction", State: "active", WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID,
			AudienceKind: source.AudienceKind, AudienceID: source.AudienceID, EvidenceIDs: []string{evidence.ID}}
		v.Sources = []Source{source}
		return nil
	})
}
