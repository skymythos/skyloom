package workspaceagent

import (
	"context"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (r *LocalConversationRepository) PendingLearning(ctx context.Context, user string) ([]api.LearningSource, error) {
	var values []api.LearningSource
	err := r.call(ctx, user, api.Request{Operation: "learning.pending"}, &values)
	return values, err
}
func (r *LocalConversationRepository) CompleteLearning(ctx context.Context, user string, source api.LearningSource) error {
	return r.call(ctx, user, api.Request{Operation: "learning.complete", WorkspaceID: source.WorkspaceID, ConversationID: source.ConversationID, TurnID: source.TurnID}, nil)
}
func (r *LocalConversationRepository) LearningText(ctx context.Context, user string, source api.LearningSource) (string, error) {
	var text string
	err := r.call(ctx, user, api.Request{Operation: "learning.text", WorkspaceID: source.WorkspaceID, ConversationID: source.ConversationID, TurnID: source.TurnID}, &text)
	return text, err
}
