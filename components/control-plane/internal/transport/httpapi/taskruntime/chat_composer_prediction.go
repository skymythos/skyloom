package taskruntime

import (
	"context"
	"errors"
	"net/http"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// ChatComposerPredictionService 只生成草稿，不接收客户端历史、工具或模型覆盖。
type ChatComposerPredictionService interface {
	PredictComposer(context.Context, iam.Principal, workspaceagent.ComposerPredictionRequest) (workspaceagent.ComposerPredictionResult, error)
}

func (h *Handler) predictChatComposer(w http.ResponseWriter, r *http.Request) {
	request, principal, ok := h.composerPredictionInput(w, r)
	if !ok {
		return
	}
	service, ok := h.services.Chat.(ChatComposerPredictionService)
	if !ok {
		unavailable(w, r, "chat.prediction_unavailable", "Composer predictions are unavailable.")
		return
	}
	result, err := service.PredictComposer(r.Context(), principal, request)
	if err != nil {
		// Speculative draft predictions should silently yield empty suggestions when canceled or busy/conflicting.
		if errors.Is(err, context.Canceled) || errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || errors.Is(err, workspaceagent.ErrSidecarCapacity) || errors.Is(err, workspaceagent.ErrConflict) {
			response.OK(w, r, workspaceagent.ComposerPredictionResult{TurnID: request.TurnID, Revision: request.Revision})
			return
		}
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) composerPredictionInput(w http.ResponseWriter, r *http.Request) (workspaceagent.ComposerPredictionRequest, iam.Principal, bool) {
	var request workspaceagent.ComposerPredictionRequest
	if !body(w, r, &request) {
		return request, iam.Principal{}, false
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	return request, principal, ok && h.requireChat(w, r)
}
