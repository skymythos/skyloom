package employeelearning

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 每种方法有独立固定 Skill；父 saga 逐项保存产物，失败后只重试未确认项。
// 子 ID 由方法正文和范围决定，独立 Skill 与随后职责形成复用同一发布身份。
func (s *Service) formationSkills(ctx context.Context, p iam.Principal, f Formation, entries []employee.Experience) (Formation, []Artifact, error) {
	if f.Plan == nil {
		for _, a := range f.Artifacts {
			if a.Kind == "skill" {
				return f, []Artifact{a}, nil
			}
		}
		if err := s.validatePublicationSources(ctx, p, f); err != nil {
			return f, nil, err
		}
		skill, err := s.publishFormationSkill(ctx, p, f, entries)
		if err != nil {
			return f, nil, err
		}
		f.Artifacts = append(f.Artifacts, skill)
		f, err = s.saveFormation(ctx, p, f, "skill-"+f.ID)
		return f, []Artifact{skill}, err
	}
	if f.OutputKind != "skill" && len(f.Plan.MethodGroups) > 1 {
		if _, ok := s.cfg.Publisher.(MultiSkillPublisher); !ok {
			return f, nil, employee.ErrUnavailable
		}
	}
	byKey := map[string]employee.Experience{}
	for _, x := range entries {
		byKey[experienceKey(x)] = x
	}
	skills := []Artifact{}
	for _, group := range f.Plan.MethodGroups {
		selected := []employee.Experience{}
		identities := []string{}
		for _, key := range group {
			x, ok := byKey[key]
			if !ok {
				return f, nil, employee.ErrForbidden
			}
			selected = append(selected, x)
			identities = append(identities, stable(key, x.Content, executableIdentity(x.Executable)))
		}
		if len(selected) == 0 {
			return f, nil, employee.ErrInvalid
		}
		sort.Strings(identities)
		raw, _ := json.Marshal(identities)
		key := stable("method-skill", p.SubjectID, f.Request.WorkspaceID, f.Request.ProjectID, string(raw))
		var skill Artifact
		for _, a := range f.Artifacts {
			if a.Kind == "skill" && a.MethodKey == key {
				skill = a
				break
			}
		}
		if skill.ID == "" {
			child := f
			child.ID = key
			child.ExperienceRefs = nil
			child.ExperienceIDs = nil
			child.ExperienceRevisions = map[string]uint64{}
			for _, x := range selected {
				child.ExperienceIDs = append(child.ExperienceIDs, x.ID)
				child.ExperienceRevisions[x.ID] = x.Revision
				for _, ref := range f.ExperienceRefs {
					if ref.EmployeeID == x.EmployeeID && ref.EntryID == x.ID {
						child.ExperienceRefs = append(child.ExperienceRefs, ref)
					}
				}
			}
			child.Request.Name = selected[0].Title
			child.Request.Intent = "复用方法：" + selected[0].Title
			var err error
			if err = s.validatePublicationSources(ctx, p, f); err != nil {
				return f, nil, err
			}
			skill, err = s.publishFormationSkill(ctx, p, child, selected)
			if err != nil {
				return f, nil, err
			}
			skill.MethodKey = key
			f.Artifacts = append(f.Artifacts, skill)
			f, err = s.saveFormation(ctx, p, f, "skill-"+f.ID+"-"+key)
			if err != nil {
				return f, nil, err
			}
		}
		skills = append(skills, skill)
	}
	return f, skills, nil
}
