package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type platformAssistantDeliveryValidator interface {
	ValidateDelivery(context.Context, botchannel.Actor, botchannel.Session) error
}

type assistantAuthorityRecorder struct {
	confirmation *assistantConfirmationCapture
	mu           sync.Mutex
	proof        botchannel.PlatformAuthority
	changed      bool
	readOnly     bool
	receipts     []json.RawMessage
}

var errAssistantSourceChanged = errors.New("platform assistant source changed")

func platformPrincipalFingerprint(principal iam.Principal) string {
	raw, _ := json.Marshal(principal)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func authorityDataDigest(raw json.RawMessage) string {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	canonical, _ := json.Marshal(value)
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// capture 只记录可信执行器标识为只读且已返回正文的操作；失败回执不成为资源读取证明。
func (r *assistantAuthorityRecorder) capture(id string, query, body, result json.RawMessage) error {
	var receipt struct {
		Status   string          `json:"status"`
		ReadOnly bool            `json:"readOnly"`
		Data     json.RawMessage `json:"data"`
	}
	if json.Unmarshal(result, &receipt) != nil {
		return ErrPlatformAssistantInvalid
	}
	if !receipt.ReadOnly {
		r.recordReceipt(result, receipt.Status)
		return nil
	}
	if receipt.Status != "completed" {
		return nil
	}
	check := botchannel.PlatformReadCheck{OperationID: id, Query: append(json.RawMessage(nil), query...), Body: append(json.RawMessage(nil), body...), DataSHA256: authorityDataDigest(receipt.Data)}
	return r.remember(check)
}

func (r *assistantAuthorityRecorder) remember(check botchannel.PlatformReadCheck) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, previous := range r.proof.Reads {
		if previous.OperationID == check.OperationID && string(previous.Query) == string(check.Query) && string(previous.Body) == string(check.Body) {
			if previous.DataSHA256 != check.DataSHA256 {
				r.changed = true
				return errAssistantSourceChanged
			}
			return nil
		}
	}
	size := len(check.Query) + len(check.Body)
	for _, check := range r.proof.Reads {
		size += len(check.Query) + len(check.Body)
	}
	if size > 64<<10 || len(r.proof.Reads) >= 24 {
		return ErrPlatformAssistantInvalid
	}
	r.proof.Reads = append(r.proof.Reads, check)
	return nil
}
func (r *assistantAuthorityRecorder) snapshot() botchannel.PlatformAuthority {
	r.mu.Lock()
	defer r.mu.Unlock()
	return botchannel.PlatformAuthority{Fingerprint: r.proof.Fingerprint, Reads: append([]botchannel.PlatformReadCheck(nil), r.proof.Reads...), ResetHistory: r.proof.ResetHistory}
}

// ValidateDelivery 在每次最终/流式投递前复验本人 IAM 与实际读取的结果投影。
// 撤销未选中的 Workspace 或对象 ACL 改变时，也不能把已排队的旧正文发送出去。
// 复验只执行只读操作；写回执不通过重新写入来“检查权限”。
func (a *larkPlatformAssistant) ValidateDelivery(ctx context.Context, actor botchannel.Actor, session botchannel.Session) error {
	proof := session.PlatformAuthority
	if proof == nil {
		return nil
	}
	principal, err := a.authorize(ctx, actor.UserID, session.WorkspaceID)
	if err != nil || actor.UserID != session.UserID || platformPrincipalFingerprint(principal) != proof.Fingerprint {
		return botchannel.ErrUnauthorized
	}
	for _, check := range proof.Reads {
		if err := a.validateRead(ctx, actor.UserID, check); err != nil {
			return err
		}
	}
	return nil
}

func (a *larkPlatformAssistant) authorizedProgress(actor botchannel.Actor, session botchannel.Session, input botchannel.Input, authority *assistantAuthorityRecorder, secret string) func(context.Context, string) error {
	if input.Progress == nil && input.ProgressWithAuthority == nil && input.ProgressSnapshot == nil {
		return nil
	}
	return assistantProgress(func(ctx context.Context, text string) error {
		proof := authority.snapshot()
		snapshot := session
		snapshot.PlatformAuthority = &proof
		if err := a.ValidateDelivery(ctx, actor, snapshot); err != nil {
			return err
		}
		if input.ProgressSnapshot != nil && session.AssistantTurn != nil {
			session.AssistantTurn.Version++
			session.AssistantTurn.Text = text
			return input.ProgressSnapshot(ctx, text, proof, session.AssistantTurn.View())
		}
		if input.ProgressWithAuthority != nil {
			return input.ProgressWithAuthority(ctx, text, proof)
		}
		return input.Progress(ctx, text)
	}, secret)
}

func (a *larkPlatformAssistant) validateRead(ctx context.Context, userID string, check botchannel.PlatformReadCheck) error {
	if !a.readOnlyOperation(ctx, userID, check.OperationID) {
		return botchannel.ErrUnauthorized
	}
	var query map[string]any
	if len(check.Query) > 0 && json.Unmarshal(check.Query, &query) != nil {
		return botchannel.ErrUnauthorized
	}
	raw, err := a.operations.Invoke(ctx, userID, "delivery-read", check.OperationID, query, check.Body)
	if err != nil {
		return botchannel.ErrUnauthorized
	}
	var receipt struct {
		Status   string          `json:"status"`
		ReadOnly bool            `json:"readOnly"`
		Data     json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &receipt) != nil {
		return botchannel.ErrUnauthorized
	}
	if !receipt.ReadOnly {
		return botchannel.ErrUnauthorized
	}
	if receipt.Status != "completed" || authorityDataDigest(receipt.Data) != check.DataSHA256 {
		return errAssistantSourceChanged
	}
	return nil
}

func (a *larkPlatformAssistant) readOnlyOperation(ctx context.Context, userID, id string) bool {
	definition, err := a.operations.Describe(ctx, userID, id)
	if err != nil {
		return false
	}
	var contract struct {
		Operation struct {
			ReadOnly bool `json:"readOnly"`
		} `json:"operation"`
	}
	return json.Unmarshal(definition, &contract) == nil && contract.Operation.ReadOnly
}
