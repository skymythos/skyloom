package workspaceagent_test

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
)

func TestRepositoryCloneDigestPreservesConversationIdempotency(t *testing.T) {
	request := workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{WorkspaceID: "workspace", ConversationID: "conversation", URL: "https://github.com/o/r.git"}}
	if got := workspaceagent.RepositoryCloneDigest(request); got != "177d3e9e849319d2b40762b28667b338e828b97514d51247fc785fed0f722a59" {
		t.Fatalf("legacy digest changed: %s", got)
	}
}
