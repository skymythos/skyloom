package workspaceagent_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

func TestRequestDigestWithoutAssistantFeaturePreservesLegacyDigest(t *testing.T) {
	type legacyRequest struct {
		WorkspaceID      string                           `json:"workspaceId"`
		UserID           string                           `json:"userId"`
		ConversationID   string                           `json:"conversationId"`
		Text             string                           `json:"text"`
		AgentBotID       string                           `json:"agentBotId,omitempty"`
		RetryTurnID      string                           `json:"retryTurnId,omitempty"`
		RuntimeID        string                           `json:"runtimeId,omitempty"`
		ConversationType workspaceagent.ConversationType  `json:"conversationType"`
		WorkMode         workspaceagent.WorkMode          `json:"workMode,omitempty"`
		DesignSession    *workspaceagent.DesignSession    `json:"designSession,omitempty"`
		QuestionResponse *workspaceagent.QuestionResponse `json:"questionResponse,omitempty"`
	}
	legacyJSON, err := json.Marshal(legacyRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: "conversation-a", Text: "same request", ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	legacySum := sha256.Sum256(legacyJSON)
	legacyDigest := hex.EncodeToString(legacySum[:])
	currentDigest := workspaceagent.RequestDigest("workspace-a", "user-a", "conversation-a", "same request", "", "", "", workspaceagent.ConversationTypeAssistantChat, "", workspaceagent.WorkModeDefault, nil, nil)
	if currentDigest != legacyDigest {
		t.Fatalf("digest without assistant feature changed: current=%s legacy=%s", currentDigest, legacyDigest)
	}
	featureDigest := workspaceagent.RequestDigest("workspace-a", "user-a", "conversation-a", "same request", "", "", "", workspaceagent.ConversationTypeAssistantChat, workspaceagent.AssistantFeatureWorkflow, workspaceagent.WorkModeDefault, nil, nil)
	if featureDigest == legacyDigest {
		t.Fatal("assistant feature was not included in the request digest")
	}
}
