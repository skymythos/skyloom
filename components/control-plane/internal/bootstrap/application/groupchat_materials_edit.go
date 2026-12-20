package application

import (
	"context"
	"encoding/base64"
	"errors"
	"path"
	"strings"

	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

type materialFileEditor interface {
	ImportConversationMaterial(context.Context, iam.Principal, material.ImportRequest) (material.ImportResult, error)
}

type materialFileImport struct {
	editor    materialFileEditor
	principal iam.Principal
	scope     groupmaterials.Scope
	input     string
}

func newMaterialFileImport(editor materialFileEditor, p iam.Principal, q groupmaterials.Scope, input string) materialFileImport {
	return materialFileImport{editor: editor, principal: p, scope: q, input: input}
}

// 材料准备沿普通 Agent 写入准入；不得退回通用无 grant 的编辑接口。
func (m materialFileImport) upload(ctx context.Context, runtimePath string, body []byte) error {
	name := strings.TrimPrefix(runtimePath, "inputs/")
	if path.Dir(name) != "group-materials/"+m.input {
		return groups.ErrInvalid
	}
	if err := recheckGroupExecutionAuthority(ctx, m.scope.WorkspaceID); err != nil {
		return err
	}
	extension := path.Ext(name)
	value := material.ImportRequest{WorkspaceID: m.scope.WorkspaceID, ConversationID: m.scope.ConversationID, InputID: m.input,
		AttachmentID: strings.TrimSuffix(path.Base(name), extension), Extension: extension, ContentBase64: base64.StdEncoding.EncodeToString(body), ContentDigest: gc.Digest(body)}
	result, err := m.editor.ImportConversationMaterial(ctx, m.principal, value)
	if err != nil {
		return materialEditError(err)
	}
	if result.Path != "inputs/"+name || result.ContentDigest != value.ContentDigest || (result.State != "created" && result.State != "present") {
		return groups.ErrWaitingContext
	}
	return nil
}

func materialEditError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, workspace.ErrForbidden) {
		return errors.Join(groups.ErrForbidden, err)
	}
	return errors.Join(groups.ErrWaitingContext, err)
}
