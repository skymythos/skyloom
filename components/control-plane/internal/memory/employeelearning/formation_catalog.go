package employeelearning

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// FormationSource 只包含当前授权的已保存经验，available 由真实状态与发布范围共同决定。
type FormationSource struct {
	EmployeeID        string   `json:"employeeId"`
	EntryID           string   `json:"entryId"`
	Revision          uint64   `json:"revision"`
	EmployeeName      string   `json:"employeeName"`
	Title             string   `json:"title"`
	Content           string   `json:"content"`
	Kind              string   `json:"kind"`
	State             string   `json:"state"`
	WorkspaceID       string   `json:"workspaceId,omitempty"`
	ProjectID         string   `json:"projectId,omitempty"`
	EvidenceIDs       []string `json:"evidenceIds"`
	Available         bool     `json:"available"`
	UnavailableReason string   `json:"unavailableReason,omitempty"`
}
type FormationSourcePage struct {
	Items []FormationSource `json:"items"`
	Page  int               `json:"page"`
	Size  int               `json:"size"`
	Total int               `json:"total"`
}
type FormationPage struct {
	Items []Formation `json:"items"`
	Page  int         `json:"page"`
	Size  int         `json:"size"`
	Total int         `json:"total"`
}

func formationPageBounds(page, size int) (int, int, error) {
	if page == 0 {
		page = 1
	}
	if size == 0 {
		size = 20
	}
	if page < 1 || uint64(page-1) > uint64(^uint(0)>>1)/uint64(max(size, 1)) || size < 1 || size > 50 {
		return 0, 0, employee.ErrInvalid
	}
	return page, size, nil
}
func (s *Service) formationOwners(ctx context.Context, p iam.Principal, ws string) ([]employee.View, error) {
	if !p.CanAccessWorkspace(ws) {
		return nil, employee.ErrForbidden
	}
	directory, ok := s.cfg.Employees.(interface {
		List(context.Context, iam.Principal, employee.ListRequest) (employee.Page, error)
	})
	if !ok {
		root, err := s.cfg.Employees.EnsureRoot(ctx, p)
		return []employee.View{{Instance: root}}, err
	}
	out := []employee.View{}
	for page := 1; ; page++ {
		result, err := directory.List(ctx, p, employee.ListRequest{Page: page, Size: 100, ExecutionScope: employee.ExecutionScope{WorkspaceID: ws}})
		if err != nil {
			return nil, err
		}
		for _, v := range result.Items {
			if v.OwnerUserID == p.SubjectID {
				out = append(out, v)
			}
		}
		if page*100 >= result.Total {
			return out, nil
		}
	}
}
func sourceAvailability(x employee.Experience, ws, project string) string {
	if x.State == "excluded" {
		return "excluded"
	}
	if x.State == "counterexample" {
		return "counterexample"
	}
	if x.State != "active" {
		return "needs_validation"
	}
	if x.AudienceKind == "group" || x.AudienceID != "" {
		return "scope_not_reusable"
	}
	if !experienceMatchesFormationScope(x, ws, project) {
		return "scope_not_reusable"
	}
	if err := ValidateWorkspacePublication(ws, []employee.Experience{x}); err != nil {
		return "scope_not_reusable"
	}
	return ""
}
func formationSource(x employee.Experience, name, ws, project string) FormationSource {
	reason := sourceAvailability(x, ws, project)
	return FormationSource{EmployeeID: x.EmployeeID, EntryID: x.ID, Revision: x.Revision, EmployeeName: name, Title: x.Title, Content: x.Content, Kind: x.Kind, State: x.State, WorkspaceID: x.WorkspaceID, ProjectID: x.ProjectID, EvidenceIDs: append([]string{}, x.EvidenceIDs...), Available: reason == "", UnavailableReason: reason}
}

// FormationSources 先按 owner、Workspace 和真实证据授权过滤，再分页；不触发扫描或提炼。
func (s *Service) FormationSources(ctx context.Context, p iam.Principal, ws string, page, size int) (FormationSourcePage, error) {
	page, size, err := formationPageBounds(page, size)
	if err != nil {
		return FormationSourcePage{}, err
	}
	owners, err := s.formationOwners(ctx, p, ws)
	if err != nil {
		return FormationSourcePage{}, err
	}
	items := []FormationSource{}
	for _, owner := range owners {
		values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: owner.EmployeeID, ExecutionScope: employee.ExecutionScope{WorkspaceID: ws}}, true)
		if err != nil {
			return FormationSourcePage{}, err
		}
		for _, v := range values {
			items = append(items, formationSource(v.Experience, owner.DisplayName, ws, ""))
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].EmployeeID+"/"+items[i].EntryID < items[j].EmployeeID+"/"+items[j].EntryID
	})
	start := min(len(items), (page-1)*size)
	return FormationSourcePage{Items: items[start:min(len(items), start+size)], Page: page, Size: size, Total: len(items)}, nil
}

// PublicFormation 重验当前权限；撤权时隐藏派生计划与引用，内部恢复事实不受影响。
func (s *Service) PublicFormation(ctx context.Context, p iam.Principal, f Formation) (Formation, error) {
	if !supportedFormationScope(f.AssetScope) {
		return Formation{}, employee.ErrNotFound
	}
	f.SourceDetails = []FormationSource{}
	hidden := false
	for _, ref := range f.ExperienceRefs {
		values, err := s.experiences(ctx, p, employee.ExperienceQuery{EmployeeID: ref.EmployeeID, EntryID: ref.EntryID}, true)
		if errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) {
			hidden = true
			continue
		}
		if err != nil {
			return f, err
		}
		if len(values) != 1 {
			hidden = true
			continue
		}
		owner, err := s.cfg.Employees.Get(ctx, p, ref.EmployeeID, employee.ExecutionScope{})
		if err != nil {
			return f, err
		}
		source := formationSource(values[0].Experience, owner.DisplayName, f.Request.WorkspaceID, f.Request.ProjectID)
		if source.Revision != ref.Revision {
			source.Available = false
			source.UnavailableReason = "revision_changed"
			f.Plan = nil
			f.FailureCode = "learning.source_changed"
		}
		f.SourceDetails = append(f.SourceDetails, source)
	}
	if hidden {
		f.FailureCode = "learning.source_unavailable"
		f.Plan = nil
		f.ExperienceRefs = nil
		f.Request.ExperienceRefs = nil
		f.ExperienceIDs = []string{}
		f.ExperienceRevisions = map[string]uint64{}
	}
	f.Request.ExperienceRefs = append([]ExperienceRef(nil), f.ExperienceRefs...)
	return f, nil
}

// Formations 从 PostgreSQL 恢复创建记录，按 Workspace 与 owner 过滤后排序分页。
func (s *Service) Formations(ctx context.Context, p iam.Principal, emp, ws string, page, size int) (FormationPage, error) {
	page, size, err := formationPageBounds(page, size)
	if err != nil {
		return FormationPage{}, err
	}
	owners, err := s.formationOwners(ctx, p, ws)
	if err != nil {
		return FormationPage{}, err
	}
	items := []Formation{}
	for _, owner := range owners {
		if emp != "" && owner.EmployeeID != emp {
			continue
		}
		values, err := s.ownerFormations(ctx, p, owner.EmployeeID, ws)
		if err != nil {
			return FormationPage{}, err
		}
		items = append(items, values...)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].ID < items[j].ID
		}
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
	start := min(len(items), (page-1)*size)
	return FormationPage{Items: items[start:min(len(items), start+size)], Page: page, Size: size, Total: len(items)}, nil
}
func (s *Service) ownerFormations(ctx context.Context, p iam.Principal, emp, ws string) ([]Formation, error) {
	rows, err := s.list(ctx, p, emp, "formation")
	if err != nil {
		return nil, err
	}
	out := []Formation{}
	for _, row := range rows {
		var f Formation
		if json.Unmarshal([]byte(row.Content), &f) != nil {
			return nil, employee.ErrUnavailable
		}
		if f.EmployeeID != emp || f.Request.WorkspaceID != ws || !supportedFormationScope(f.AssetScope) {
			continue
		}
		f.Revision = row.Revision
		f, err = s.PublicFormation(ctx, p, f)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func experienceMatchesFormationScope(x employee.Experience, ws, project string) bool {
	if x.Generalized {
		return true
	}
	return (x.WorkspaceID == "" || x.WorkspaceID == ws) && (x.ProjectID == "" || x.ProjectID == project)
}
