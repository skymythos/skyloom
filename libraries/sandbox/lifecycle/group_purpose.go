package sandbox

import "errors"

// PurposeGroup 的 OwnerID 是稳定群标识，不能使用管理员或成员身份。
const PurposeGroup Purpose = "group"

func (spec SandboxSpec) validateGroupPurpose() error {
	if !validOpaqueIdentity(spec.OwnerID) || spec.WorkspaceID != "" {
		return errors.New("group sandbox requires a group owner ID and no workspace ID")
	}
	if declaresRepository(spec.Bootstrap.Repository) {
		return errors.New("group sandbox must not declare a repository")
	}
	workspace := spec.PersistentWorkspace
	if workspace == nil || workspace.Identity == "" || workspace.BootstrapOwnerID != spec.OwnerID || workspace.BootstrapEnvironmentID == "" {
		return errors.New("group sandbox requires an identity-bound persistent workspace owned by the group")
	}
	return workspace.Validate()
}
