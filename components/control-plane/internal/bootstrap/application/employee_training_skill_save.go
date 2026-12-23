package application

import (
	"context"
	"errors"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type trainingSkillSaveTarget struct {
	workspaceID string
	current     capabilityregistry.Capability
	tree        skillworkspace.Draft
}

// saveTrainingFiles 保存完整可编辑文件树后返回精确执行快照；工作区与依赖基线取自当前员工配置。
func (a *employeeFormationPublisher) saveTrainingFiles(ctx context.Context, p iam.Principal, f employeelearning.Formation, workspaceID string, source []employee.CapabilityRef, bundle skillbundle.Result) (employeelearning.Artifact, error) {
	if a.skillWorkspace == nil || a.capabilities == nil {
		return employeelearning.Artifact{}, employee.ErrUnavailable
	}
	target, err := a.trainingFileTarget(ctx, p, workspaceID, bundle.Metadata.Name)
	if err != nil {
		return employeelearning.Artifact{}, err
	}
	return a.saveTrainingTarget(ctx, p, f, target, source, bundle)
}

func (a *employeeFormationPublisher) trainingFileTarget(ctx context.Context, p iam.Principal, workspaceID, name string) (trainingSkillSaveTarget, error) {
	target := trainingSkillSaveTarget{workspaceID: workspaceID}
	var err error
	target.current, err = a.trainingCurrentSkill(ctx, p, workspaceID, name)
	if err != nil {
		return target, err
	}
	target.tree, err = a.trainingSkillTree(ctx, p, workspaceID, name)
	if err != nil {
		return target, trainingSkillSaveError(err)
	}
	if target.current.ID != "" && target.tree.ID != "" && target.current.ID != target.tree.ID {
		return target, employee.ErrRevisionConflict
	}
	return target, nil
}

func (a *employeeFormationPublisher) trainingCurrentSkill(ctx context.Context, p iam.Principal, workspaceID, name string) (capabilityregistry.Capability, error) {
	current, err := a.capabilities.GetManaged(ctx, p, capabilityregistry.ScopeWorkspace, workspaceID, capabilityregistry.KindSkill, name)
	if errors.Is(err, capabilityregistry.ErrNotFound) {
		return capabilityregistry.Capability{}, nil
	}
	if err != nil {
		return current, trainingSkillSaveError(err)
	}
	if current.OwnerUserID != p.SubjectID || current.Owner != p.SubjectID || current.WorkspaceID != workspaceID || current.Scope != capabilityregistry.ScopeWorkspace {
		return current, employee.ErrForbidden
	}
	return current, nil
}

func (a *employeeFormationPublisher) saveTrainingTarget(ctx context.Context, p iam.Principal, f employeelearning.Formation, target trainingSkillSaveTarget, source []employee.CapabilityRef, bundle skillbundle.Result) (employeelearning.Artifact, error) {
	version := capabilityregistry.SavedSnapshotVersion(bundle.SHA256)
	matches := trainingTreeMatches(target.tree, bundle.SHA256)
	if target.current.Tags["latest"] == version && matches {
		return savedTrainingSkillArtifact(target.current, version, bundle.SHA256)
	}
	if matches && (target.current.ID == "" || target.tree.RuntimeRevision > target.current.SourceRevision) {
		return a.syncTrainingTree(ctx, p, target.tree, bundle)
	}
	if err := target.validateReplacement(source, bundle.SHA256); err != nil {
		return employeelearning.Artifact{}, err
	}
	if err := a.storeTrainingTree(ctx, p, f, target, bundle); err != nil {
		return a.recoverTrainingTree(ctx, p, target.workspaceID, bundle, err)
	}
	saved, err := a.capabilities.GetManaged(ctx, p, capabilityregistry.ScopeWorkspace, target.workspaceID, capabilityregistry.KindSkill, bundle.Metadata.Name)
	if err != nil {
		return employeelearning.Artifact{}, trainingSkillSaveError(err)
	}
	return savedTrainingSkillArtifact(saved, version, bundle.SHA256)
}

func (target trainingSkillSaveTarget) validateReplacement(source []employee.CapabilityRef, digest string) error {
	if trainingSkillBaselineMatches(source, target.current, target.tree) {
		return nil
	}
	if target.tree.ID != "" && !trainingTreeMatches(target.tree, digest) {
		return employee.ErrRevisionConflict
	}
	if target.current.ID != "" && target.current.Tags["latest"] != capabilityregistry.SavedSnapshotVersion(digest) {
		return employee.ErrRevisionConflict
	}
	return nil
}

func (a *employeeFormationPublisher) storeTrainingTree(ctx context.Context, p iam.Principal, f employeelearning.Formation, target trainingSkillSaveTarget, bundle skillbundle.Result) error {
	files := make([]skillworkspace.File, 0, len(bundle.Files))
	for _, file := range bundle.Files {
		files = append(files, skillworkspace.File{Path: file.Path, Data: file.Content, Mode: uint32(file.Mode)})
	}
	id := target.tree.ID
	if id == "" {
		id = target.current.ID
	}
	_, err := a.skillWorkspace.SaveFiles(ctx, p, skillworkspace.SaveFilesRequest{WorkspaceID: target.workspaceID, CapabilityID: id, Name: bundle.Metadata.Name, Scope: capabilityregistry.ScopeWorkspace, DisplayName: f.Request.Name, Owner: p.SubjectID, Files: files, ExpectedRevision: target.tree.Revision})
	return err
}

func (a *employeeFormationPublisher) recoverTrainingTree(ctx context.Context, p iam.Principal, workspaceID string, bundle skillbundle.Result, saveErr error) (employeelearning.Artifact, error) {
	tree, err := a.trainingSkillTree(ctx, p, workspaceID, bundle.Metadata.Name)
	if err == nil && trainingTreeMatches(tree, bundle.SHA256) {
		if recovered, recoverErr := a.syncTrainingTree(ctx, p, tree, bundle); recoverErr == nil {
			return recovered, nil
		}
	}
	return employeelearning.Artifact{}, trainingSkillSaveError(saveErr)
}

func trainingTreeMatches(tree skillworkspace.Draft, digest string) bool {
	return tree.Validation != nil && tree.Validation.Valid && tree.Validation.SHA256 == digest
}

// syncTrainingTree 仅修复已持久化且摘要一致的权威文件树，不新增文件树修订。
func (a *employeeFormationPublisher) syncTrainingTree(ctx context.Context, p iam.Principal, tree skillworkspace.Draft, bundle skillbundle.Result) (employeelearning.Artifact, error) {
	saved, err := a.capabilities.SaveCurrent(ctx, p, capabilityregistry.SaveCurrentRequest{CapabilityID: tree.ID, Scope: tree.Scope, WorkspaceID: tree.WorkspaceID, OwnerUserID: tree.OwnerUserID, CreatedAt: tree.CreatedAt, Name: tree.Name, DisplayName: tree.DisplayName, Owner: tree.Owner, Revision: tree.RuntimeRevision, Files: bundle.Files})
	if err != nil {
		var readErr error
		saved, readErr = a.capabilities.GetManaged(ctx, p, tree.Scope, tree.WorkspaceID, capabilityregistry.KindSkill, tree.Name)
		if readErr != nil {
			return employeelearning.Artifact{}, trainingSkillSaveError(err)
		}
	}
	return savedTrainingSkillArtifact(saved, capabilityregistry.SavedSnapshotVersion(bundle.SHA256), bundle.SHA256)
}

func (a *employeeFormationPublisher) trainingSkillTree(ctx context.Context, p iam.Principal, workspaceID, name string) (skillworkspace.Draft, error) {
	values, err := a.skillWorkspace.List(ctx, p, skillworkspace.ListRequest{WorkspaceID: workspaceID, IncludeInternal: true})
	if err != nil {
		return skillworkspace.Draft{}, err
	}
	for _, value := range values {
		if value.Name != name {
			continue
		}
		if value.Unpublished {
			return skillworkspace.Draft{}, employee.ErrRevisionConflict
		}
		if value.OwnerUserID != p.SubjectID || value.Owner != p.SubjectID || value.WorkspaceID != workspaceID || value.Scope != capabilityregistry.ScopeWorkspace {
			return skillworkspace.Draft{}, employee.ErrForbidden
		}
		return a.skillWorkspace.Get(ctx, p, skillworkspace.GetRequest{WorkspaceID: workspaceID, CapabilityID: value.ID})
	}
	return skillworkspace.Draft{}, nil
}

// 只有冻结角色正引用当前方法快照时，后续训练才可替换该方法，避免并行操作互相覆盖。
func trainingSkillBaselineMatches(source []employee.CapabilityRef, current capabilityregistry.Capability, tree skillworkspace.Draft) bool {
	if current.ID == "" || tree.Validation == nil || !tree.Validation.Valid || current.Draft != nil {
		return false
	}
	for _, release := range current.Releases {
		if release.Version == current.Tags["latest"] && release.YankedAt == nil && release.SHA256 == tree.Validation.SHA256 {
			return trainingRoleReferencesSkill(source, current.Name, release)
		}
	}
	return false
}

func trainingRoleReferencesSkill(source []employee.CapabilityRef, name string, release capabilityregistry.Release) bool {
	for _, ref := range source {
		if ref.Kind == "skill" && ref.Name == name && ref.Version == release.Version && ref.Digest == "sha256:"+release.SHA256 {
			return true
		}
	}
	return false
}

func savedTrainingSkillArtifact(value capabilityregistry.Capability, version, digest string) (employeelearning.Artifact, error) {
	if value.Tags["latest"] != version || value.Draft != nil {
		return employeelearning.Artifact{}, employee.ErrRevisionConflict
	}
	for _, release := range value.Releases {
		if release.Version != version {
			continue
		}
		if release.SHA256 != digest {
			return employeelearning.Artifact{}, employee.ErrIdempotencyConflict
		}
		if release.YankedAt == nil {
			return employeelearning.Artifact{Kind: "skill", ID: value.ID, Name: value.Name, Version: version, Digest: "sha256:" + digest}, nil
		}
	}
	return employeelearning.Artifact{}, employee.ErrUnavailable
}

func trainingSkillSaveError(err error) error {
	switch {
	case errors.Is(err, skillworkspace.ErrRevisionConflict), errors.Is(err, capabilityregistry.ErrRevisionConflict):
		return employee.ErrRevisionConflict
	case errors.Is(err, skillworkspace.ErrForbidden), errors.Is(err, capabilityregistry.ErrForbidden):
		return employee.ErrForbidden
	case errors.Is(err, skillworkspace.ErrInvalid), errors.Is(err, capabilityregistry.ErrInvalid):
		return employee.ErrInvalid
	default:
		return err
	}
}
