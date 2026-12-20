package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func hasExecutableExperience(entries []employee.Experience) bool {
	for _, entry := range entries {
		if entry.Executable != nil {
			return true
		}
	}
	return false
}

// skillExecutable 保存固定源码与完整可编辑文件树；每次重试仍重新鉴权并校验源码摘要。
func (a employeeFormationPublisher) skillExecutable(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience) (employeelearning.Artifact, error) {
	if a.learning == nil || a.capabilities == nil || a.skillWorkspace == nil {
		return employeelearning.Artifact{}, employee.ErrUnavailable
	}
	if err := executableFormationScope(p, f, entries); err != nil {
		return employeelearning.Artifact{}, err
	}
	_, bundle, err := a.compileExecutableSkill(ctx, p, f, entries)
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	return a.saveTrainingFiles(ctx, p, f, f.Request.WorkspaceID, nil, bundle)
}

func executableFormationScope(p iam.Principal, f employeelearning.Formation, entries []employee.Experience) error {
	if !executableFormationAuthorized(p, f) {
		return employee.ErrForbidden
	}
	if f.AssetScope != "workspace" || len(f.ID) < 24 || !hasExecutableExperience(entries) {
		return employee.ErrInvalid
	}
	for _, entry := range entries {
		if err := executableEntryScope(f, entry); err != nil {
			return err
		}
	}
	return nil
}

func executableFormationAuthorized(p iam.Principal, f employeelearning.Formation) bool {
	return p.SubjectID != "" && !p.IsService() && p.Status == iam.UserActive && p.CanAccessWorkspace(f.Request.WorkspaceID)
}

func executableEntryScope(f employeelearning.Formation, entry employee.Experience) error {
	if err := executableEntryReady(entry); err != nil {
		return err
	}
	if entry.WorkspaceID == "" {
		return employee.ErrForbidden
	}
	if entry.Generalized {
		return nil
	}
	if entry.Kind != "instruction" || entry.ProjectID != "" {
		return employee.ErrNotReady
	}
	if entry.WorkspaceID != f.Request.WorkspaceID {
		return employee.ErrForbidden
	}
	return nil
}

func executableEntryReady(entry employee.Experience) error {
	if entry.State != "active" || entry.ID == "" || entry.EmployeeID == "" || entry.Revision == 0 {
		return employee.ErrNotReady
	}
	if entry.PrivateSource || entry.AudienceKind != "" || entry.AudienceID != "" {
		return employee.ErrForbidden
	}
	return nil
}

func (a employeeFormationPublisher) compileExecutableSkill(ctx context.Context, p iam.Principal, f employeelearning.Formation, entries []employee.Experience) (string, skillbundle.Result, error) {
	files, err := a.executableSkillFiles(ctx, p, f, entries)
	if err != nil {
		return "", skillbundle.Result{}, err
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		return "", skillbundle.Result{}, err
	}
	bundle, err := compiler.Compile(files)
	return executableSkillManifest(p, f), bundle, err
}
