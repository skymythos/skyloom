package workspaceagent

import (
	"context"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) frozenRunnerDispatchSource(ctx context.Context, p iam.Principal, record api.ProjectDispatchRecord, source Turn) (Turn, error) {
	detail, err := a.turns.GetConversation(ctx, p.SubjectID, record.Operation.WorkspaceID, record.Operation.ParentConversationID)
	if err != nil {
		return source, err
	}
	for _, turn := range detail.Turns {
		if turn.ID == record.SourceTurn && turn.MessageID == record.SourceMessageID {
			source.MessageID, source.Text = record.SourceMessageID, turn.Text
			return source, nil
		}
	}
	for _, message := range detail.Messages {
		if message.ID == record.SourceMessageID && deliveredMainInput(message, record.SourceTurn) {
			source.MessageID, source.Text = message.ID, message.Text
			return source, nil
		}
	}
	return source, ErrConflict
}
