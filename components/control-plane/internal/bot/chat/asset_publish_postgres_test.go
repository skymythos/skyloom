package workspaceagent_test

import (
	"encoding/json"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 验证真实 PostgreSQL 类型约束、重复创建冲突映射及回执往返；旧提案不会被迁移删除。
func TestPostgresAssetPublishProposalMigrationAndReceipt(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "asset-publish")
	turns, _ := workspaceagent.New(repository)
	accepted, err := turns.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "发布员工", IdempotencyKey: "publish", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	service, _ := workspaceagent.NewProposalService(repository)
	employeeTool, _ := workspaceagent.NewAuthorizedProposalTool(service, accepted.Conversation.ID, accepted.Turn.ID, workspace, user)
	employee, err := employeeTool.ProposeEmployee(t.Context(), workspaceagent.ProposalEmployeeInput{Summary: "创建员工", Name: "员工"})
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(t.Context(), identity.Principal{SubjectID: user, WorkspaceIDs: []string{workspace}}, workspace, employee.ID); err != nil {
		t.Fatal(err)
	}
	input := workspaceagent.ProposeActionRequest{ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, WorkspaceID: workspace, UserID: user, Kind: workspaceagent.ActionAssetPublish, Summary: "发布员工 1.0.0", Payload: json.RawMessage(`{"operationId":"marketplaceAssetPublish","body":{"assetId":"employee","scope":"workspace","version":"1.0.0","notes":"first","expectedRevision":1},"contractDigest":"digest","expiresAt":"2099-01-01T00:00:00Z"}`)}
	proposal, err := service.Propose(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := service.Propose(t.Context(), input)
	if err != nil || repeated.ID != proposal.ID {
		t.Fatalf("replay=%+v err=%v", repeated, err)
	}
	_, execute, err := repository.DecideProposal(t.Context(), user, workspace, proposal.ID, workspaceagent.ProposalApprove, 1, "stable-publish", time.Now())
	if err != nil || !execute {
		t.Fatalf("execute=%v err=%v", execute, err)
	}
	result := workspaceagent.ActionResult{ResourceKind: "asset_publish_receipt", ResourceID: proposal.ID, Receipt: json.RawMessage(`{"status":"rejected","httpStatus":409}`)}
	if _, err := repository.CompleteProposal(t.Context(), proposal.ID, "stable-publish", result, time.Now()); err != nil {
		t.Fatal(err)
	}
	stored, err := repository.GetProposal(t.Context(), user, workspace, proposal.ID)
	if err != nil || stored.Result == nil {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
	var receipt struct {
		Status     string `json:"status"`
		HTTPStatus int    `json:"httpStatus"`
	}
	if json.Unmarshal(stored.Result.Receipt, &receipt) != nil || receipt.Status != "rejected" || receipt.HTTPStatus != 409 {
		t.Fatalf("receipt changed: %s", stored.Result.Receipt)
	}
}
