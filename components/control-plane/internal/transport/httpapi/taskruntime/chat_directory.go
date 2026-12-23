package taskruntime

import (
	"context"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
)

type personalConversationPageReader interface {
	ListPersonalConversationsPage(context.Context, identity.Principal, string, workspaceagent.ConversationType, int, int) (workspaceagent.ConversationPage, error)
}

func readPersonalConversationPage(ctx context.Context, service ChatService, principal identity.Principal, workspace string, kind workspaceagent.ConversationType, query decode.Page) (workspaceagent.ConversationPage, error) {
	if query.Page < 1 || query.Size < 1 || query.Page-1 > (int(^uint(0)>>1)-query.Size)/query.Size {
		return workspaceagent.ConversationPage{}, workspaceagent.ErrInvalid
	}
	if reader, ok := service.(personalConversationPageReader); ok {
		return reader.ListPersonalConversationsPage(ctx, principal, workspace, kind, query.Page, query.Size)
	}
	items, err := service.ListPersonalConversations(ctx, principal, workspace, kind)
	if err != nil {
		return workspaceagent.ConversationPage{}, err
	}
	return workspaceagent.ConversationPage{Items: paginate(items, query), Total: len(items)}, nil
}
