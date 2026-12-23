package employeelearning

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// CopyLearning 把调用者当前可读的来源员工证据与经验冻结到新员工。
// 只复制个人受众且来源仍可解析的条目；原员工记录不改写，原始聊天正文不进入副本。
// 新员工拥有独立 revision，不继承来源的 CAS。
func (s *Service) CopyLearning(ctx context.Context, p iam.Principal, source, target string) error {
	if source == "" || target == "" || source == target {
		return employee.ErrInvalid
	}
	if err := s.access(ctx, p, source, ""); err != nil {
		return err
	}
	if err := s.access(ctx, p, target, ""); err != nil {
		return err
	}
	if err := s.copyEvidence(ctx, p, source, target); err != nil {
		return err
	}
	return s.copyExperiences(ctx, p, source, target)
}

func (s *Service) copyEvidence(ctx context.Context, p iam.Principal, source, target string) error {
	items, err := s.Evidence(ctx, p, source)
	if err != nil {
		return err
	}
	existing, err := s.projectMemoryIDs(ctx, p, target, "evidence")
	if err != nil {
		return err
	}
	for _, value := range items {
		if !audienceMatches(value.Source.AudienceKind, value.Source.AudienceID, "", "") {
			continue
		}
		if existing[value.ID] {
			continue
		}
		value.EmployeeID = target
		if err = s.saveCopied(ctx, p, target, "evidence", value.ID, "工作证据", source, value); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) copyExperiences(ctx context.Context, p iam.Principal, source, target string) error {
	values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: source}, false)
	if err != nil {
		return err
	}
	existing, err := s.projectMemoryIDs(ctx, p, target, "experience")
	if err != nil {
		return err
	}
	for _, value := range values {
		if existing[value.Experience.ID] {
			continue
		}
		value.persisted = nil
		value.Experience.EmployeeID = target
		value.Experience.Revision = 0
		value.LastCommandID, value.LastCommandFingerprint = "", ""
		if err = s.saveCopied(ctx, p, target, "experience", value.Experience.ID, value.Experience.Title, source, value); err != nil {
			return err
		}
	}
	return nil
}

// saveCopied 用内容幂等键写入副本；并发或重试已写入时保留先落盘的快照。
func (s *Service) saveCopied(ctx context.Context, p iam.Principal, target, kind, id, title, source string, value any) error {
	_, err := s.save(ctx, p, target, kind, id, title, stable("copy-learning", source, kind, id), 0, value)
	if errors.Is(err, employee.ErrRevisionConflict) {
		return nil
	}
	return err
}

func (s *Service) projectMemoryIDs(ctx context.Context, p iam.Principal, emp, kind string) (map[string]bool, error) {
	items, err := s.list(ctx, p, emp, kind)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(items))
	for _, item := range items {
		ids[item.ID] = true
	}
	return ids, nil
}
