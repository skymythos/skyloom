package taskruntime

import (
	"context"
	"net/http"
	"strconv"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type chatHistoryService interface {
	GetConversationPage(context.Context, iam.Principal, string, string, api.HistoryQuery) (workspaceagent.ConversationDetail, error)
	GetConversationEventHistory(context.Context, iam.Principal, string, string, api.EventHistoryQuery) (api.EventHistoryPage, error)
}

func (h *Handler) readLatestConversationDetail(ctx context.Context, principal iam.Principal, workspaceID, conversationID string) (workspaceagent.ConversationDetail, error) {
	if service, ok := h.services.Chat.(chatHistoryService); ok {
		return service.GetConversationPage(ctx, principal, workspaceID, conversationID, api.HistoryQuery{Limit: 50})
	}
	return h.services.Chat.GetConversation(ctx, principal, workspaceID, conversationID)
}

func (h *Handler) getConversationPage(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true}, decode.Field{Name: "limit"}, decode.Field{Name: "beforeOrdinal"}, decode.Field{Name: "beforeMessageId"}, decode.Field{Name: "messageId"}, decode.Field{Name: "turnId"})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	page, err := decodeHistoryQuery(values)
	if err != nil {
		invalid(w, r)
		return
	}
	service, ok := h.services.Chat.(chatHistoryService)
	if !ok {
		chatFailure(w, r, workspaceagent.ErrAgentServerUnavailable)
		return
	}
	value, err := service.GetConversationPage(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"), page)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func decodeHistoryQuery(values decode.Values) (api.HistoryQuery, error) {
	limit, err := historyLimit(values.String("limit"), 200)
	if err != nil {
		return api.HistoryQuery{}, err
	}
	page := api.HistoryQuery{Limit: limit, MessageID: values.String("messageId"), TurnID: values.String("turnId")}
	if page.MessageID != "" && page.TurnID != "" {
		return api.HistoryQuery{}, workspaceagent.ErrInvalid
	}
	page.Before, err = decodeHistoryCursor(values.String("beforeOrdinal"), values.String("beforeMessageId"))
	if err != nil {
		return api.HistoryQuery{}, err
	}
	if page.Before != nil && (page.MessageID != "" || page.TurnID != "") {
		return api.HistoryQuery{}, workspaceagent.ErrInvalid
	}
	return page, nil
}

func decodeHistoryCursor(ordinal, id string) (*api.MessageCursor, error) {
	if ordinal == "" && id == "" {
		return nil, nil
	}
	value, err := strconv.ParseInt(ordinal, 10, 64)
	if err != nil || value < 0 || id == "" {
		return nil, workspaceagent.ErrInvalid
	}
	return &api.MessageCursor{Ordinal: value, ID: id}, nil
}

func historyLimit(value string, maximum int) (int, error) {
	if value == "" {
		return 0, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > maximum {
		return 0, workspaceagent.ErrInvalid
	}
	return limit, nil
}

func (h *Handler) getConversationEventHistory(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true}, decode.Field{Name: "afterCursor"}, decode.Field{Name: "throughCursor", Required: true}, decode.Field{Name: "limit"}, decode.Field{Name: "turnIds", Repeated: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	page, err := decodeEventHistoryQuery(values)
	if err != nil {
		invalid(w, r)
		return
	}
	service, ok := h.services.Chat.(chatHistoryService)
	if !ok {
		chatFailure(w, r, workspaceagent.ErrAgentServerUnavailable)
		return
	}
	value, err := service.GetConversationEventHistory(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"), page)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func decodeEventHistoryQuery(values decode.Values) (api.EventHistoryQuery, error) {
	limit, err := historyLimit(values.String("limit"), 256)
	if err != nil {
		return api.EventHistoryQuery{}, err
	}
	after := uint64(0)
	if text := values.String("afterCursor"); text != "" {
		after, err = strconv.ParseUint(text, 10, 64)
		if err != nil {
			return api.EventHistoryQuery{}, err
		}
	}
	through, err := strconv.ParseUint(values.String("throughCursor"), 10, 64)
	if err != nil || after > through {
		return api.EventHistoryQuery{}, workspaceagent.ErrInvalid
	}
	return api.EventHistoryQuery{AfterCursor: after, ThroughCursor: through, Limit: limit, TurnIDs: values.Strings("turnIds")}, nil
}
