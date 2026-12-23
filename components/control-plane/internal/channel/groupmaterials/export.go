package groupmaterials

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func runtimePath(input string, m gc.Material) string {
	ext := strings.ToLower(filepath.Ext(m.Name))
	switch m.MediaType {
	case "image/png":
		ext = ".png"
	case "image/jpeg":
		ext = ".jpg"
	case "image/webp":
		ext = ".webp"
	case "application/pdf":
		ext = ".pdf"
	}
	if !slices.Contains([]string{".pdf", ".docx", ".xlsx", ".doc", ".xls", ".png", ".jpg", ".webp"}, ext) {
		ext = ".bin"
	}
	return "inputs/group-materials/" + input + "/" + m.ID + ext
}

// RawFile 只导出本次本人执行的原文；调用方仍复验原群权限并写入本人 Runner 的 inputs。
func (s *Service) RawFile(ctx context.Context, q Scope, input string, a gc.Attachment) ([]byte, error) {
	var key, digest string
	err := s.Pool.QueryRow(ctx, `SELECT f.raw_key,f.raw_digest FROM fusion_group_material_files f JOIN fusion_group_material_inputs i ON i.id=f.input_id WHERE i.id=$1 AND i.execution_id=$2 AND i.owner_id=$3 AND i.workspace_id=$4 AND i.conversation_id=$5 AND f.attachment_id=$6 AND i.state='ready' AND i.expires_at>now()`, input, q.ExecutionID, q.OwnerID, q.WorkspaceID, q.ConversationID, a.ID).Scan(&key, &digest)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, nil
	}
	body, err := s.Bodies.Get(ctx, key, MaxFileBytes)
	if err != nil {
		return nil, err
	}
	if gc.Digest(body) != digest {
		return nil, ErrInvalid
	}
	return body, nil
}
