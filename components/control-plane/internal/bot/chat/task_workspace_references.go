package workspaceagent

import (
	"encoding/json"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

func appendWorkspaceReferences(result *native.ComposerRuntime, workspace string, selection *native.ComposerSelection) error {
	refs := selection.WorkspaceReferences
	if len(refs) == 0 {
		return nil
	}
	if refs[0].Target.WorkspaceID != workspace || !taskworkspace.ValidateReferences(refs, refs[0].Target) {
		return ErrInvalid
	}
	content, err := json.Marshal(refs)
	if err != nil {
		return ErrInvalid
	}
	result.Instructions += "\n\n用户选择的工作区内容（固定引用字节；来源版本、stage 和未保存状态见记录）：\n" + string(content)
	return nil
}
