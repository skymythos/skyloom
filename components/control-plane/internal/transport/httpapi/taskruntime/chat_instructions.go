package taskruntime

import (
	"context"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type chatInstructionService interface {
	PreviewInstructions(context.Context, iam.Principal, string, string, string) (*workspaceagent.InstructionSnapshot, error)
}

func (h *Handler) previewChatInstructions(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId"}, decode.Field{Name: "projectId"})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatInstructionService)
	if !ok {
		unavailable(w, r, "chat.instructions_unavailable", "指令预览不可用。")
		return
	}
	snapshot, err := service.PreviewInstructions(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"), values.String("projectId"))
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	// UI 仅预览使用规则；冻结包文件只向执行中的只读工具提供，避免每次预览传输整包。
	for i := range snapshot.Sources {
		snapshot.Sources[i].Files = nil
	}
	response.OK(w, r, snapshot)
}
