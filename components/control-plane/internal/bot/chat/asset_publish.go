package workspaceagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// ActionAssetPublish 是资产发布/晋升的待确认动作；不是创建草稿或执行 Task。
const ActionAssetPublish ActionKind = "asset.publish"

// AssetPublishOperation 固定用户确认的 API 合同和参数，不接受 URL、身份或请求头。
// 例如 marketplaceAssetPublish + revision=3 → 仅发布该草稿；修改后的 revision 必须重新确认。
type AssetPublishOperation struct {
	OperationID    string          `json:"operationId"`
	Query          map[string]any  `json:"query,omitempty"`
	Body           json.RawMessage `json:"body"`
	ContractDigest string          `json:"contractDigest"`
	ExpiresAt      time.Time       `json:"expiresAt"`
}

// AssetPublishOperationAllowed 限定 Console 助手本次新增的写能力。
// 非发布操作（包括删除、凭据、权限配置）不能借发布确认执行。
func AssetPublishOperationAllowed(id string) bool {
	switch id {
	case "marketplaceAssetPublish", "marketplaceAssetPromote", "flowPublish", "worknodePublish", "capabilitySkillDraftPublish", "capabilityPublish", "environmentConfigPublish", "coworkDefinitionPublish":
		return true
	default:
		return false
	}
}

// SetAssetPublishExecutor 在启动时绑定发布执行器，保留既有 Task 执行器不变。
func (service *ProposalService) SetAssetPublishExecutor(executor ActionExecutor) error {
	if service == nil || executor == nil {
		return ErrInvalid
	}
	service.assetPublisher = executor
	return nil
}

// proposeAssetPublish 让同一 Turn 的同一冻结操作恢复原确认；模型重复调用不能生成第二次发布。
// 到期时间不参与身份：Worker 重试不得通过刷新有效期复活原确认。
func (service *ProposalService) proposeAssetPublish(ctx context.Context, request ProposeActionRequest) (ActionProposal, error) {
	var operation AssetPublishOperation
	if json.Unmarshal(request.Payload, &operation) != nil {
		return ActionProposal{}, ErrInvalid
	}
	operation.ExpiresAt = time.Time{}
	canonical, err := json.Marshal(operation)
	if err != nil {
		return ActionProposal{}, err
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{request.UserID, request.WorkspaceID, request.ConversationID, request.TurnID, string(canonical)}, "\x00")))
	id := "asset-publish-" + hex.EncodeToString(sum[:20])
	now := service.now().UTC()
	proposal, err := service.repository.CreateProposal(ctx, ActionProposal{ID: id, ConversationID: request.ConversationID, TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, UserID: request.UserID, Kind: request.Kind, Summary: request.Summary, Payload: cloneJSON(request.Payload), Status: ProposalPending, Revision: 1, CreatedAt: now, UpdatedAt: now})
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrIdempotencyConflict) {
		return service.repository.GetProposal(ctx, request.UserID, request.WorkspaceID, id)
	}
	return proposal, err
}

func validAssetPublishPayload(payload json.RawMessage) bool {
	var operation AssetPublishOperation
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&operation) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return false
	}
	return AssetPublishOperationAllowed(operation.OperationID) && operation.ContractDigest != "" && !operation.ExpiresAt.IsZero() && len(operation.Body) > 0 && json.Valid(operation.Body) && strings.HasPrefix(strings.TrimSpace(string(operation.Body)), "{")
}
