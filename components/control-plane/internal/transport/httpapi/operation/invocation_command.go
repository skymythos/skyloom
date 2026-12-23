package operation

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
)

func (plan *invocationPlan) bindCommand(principal iam.Principal, requestID string) json.RawMessage {
	if strings.TrimSpace(requestID) == "" || len(requestID) > 1024 {
		return plan.outcome("invalid_request", http.StatusBadRequest, nil, "写操作缺少稳定的消息命令标识。")
	}
	key := sha256.Sum256([]byte(requestID))
	plan.command = idempotency.Identity{ActorID: principal.SubjectID, OperationID: "platform-assistant:" + plan.definition.OperationID, Key: hex.EncodeToString(key[:])}
	authorization, _ := json.Marshal(principal)
	fingerprint := sha256.Sum256(authorization)
	material := plan.definition.Method + "\x00" + plan.definition.Path + "\x00" + plan.query.Encode() + "\x00" + string(plan.body) + "\x00" + hex.EncodeToString(fingerprint[:])
	checksum := sha256.Sum256([]byte(material))
	plan.digest = hex.EncodeToString(checksum[:])
	return nil
}

func (plan invocationPlan) begin(ctx context.Context, store idempotency.Store) json.RawMessage {
	if plan.definition.ReadOnly {
		return nil
	}
	replay, err := store.Begin(ctx, plan.command, plan.digest)
	switch {
	case errors.Is(err, idempotency.ErrConflict):
		return plan.outcome("conflict", http.StatusConflict, nil, "同一命令的输入或授权已变化；未再次执行。")
	case errors.Is(err, idempotency.ErrInProgress):
		return plan.outcome("unknown", http.StatusConflict, nil, "原命令仍在执行或结果尚未确认；未重复执行，请查询业务当前状态。")
	case err != nil:
		return plan.outcome("unavailable", http.StatusServiceUnavailable, nil, "命令回执存储不可用；未执行。")
	case replay != nil:
		return plan.replay(replay)
	default:
		return nil
	}
}

func (plan invocationPlan) replay(replay *idempotency.Replay) json.RawMessage {
	var receipt map[string]any
	if json.Unmarshal(replay.Body, &receipt) != nil {
		return plan.outcome("unknown", http.StatusServiceUnavailable, nil, "原命令回执无法读取；未重复执行。")
	}
	receipt["readOnly"] = plan.definition.ReadOnly
	raw, _ := json.Marshal(receipt)
	return raw
}

func (plan invocationPlan) request(ctx context.Context, userID string, bindActor func(context.Context, string) context.Context) (*http.Request, json.RawMessage) {
	requestURL := &url.URL{Path: plan.definition.Path, RawQuery: plan.query.Encode()}
	request := &http.Request{Method: plan.definition.Method, URL: requestURL, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(plan.body)), ContentLength: int64(len(plan.body))}
	request = request.WithContext(bindActor(ctx, userID))
	request.Header.Set("Accept", "application/json")
	if len(plan.body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	key, err := plan.protocolKey()
	if err != nil {
		return nil, plan.outcome("unavailable", http.StatusServiceUnavailable, nil, "无法准备只读查询；未执行。")
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	return request, nil
}

// protocolKey 为只读 POST 满足原命令头协议，每次新 key 令 HTTP 缓存不能替代实时授权。
// 写命令始终沿用持久键；只读查询不进入桥的写命令账本。
func (plan invocationPlan) protocolKey() (string, error) {
	if !plan.definition.ReadOnly {
		return "platform-assistant-" + plan.command.Key, nil
	}
	if plan.definition.Method == http.MethodGet {
		return "", nil
	}
	var queryKey [16]byte
	_, err := rand.Read(queryKey[:])
	return "platform-assistant-query-" + hex.EncodeToString(queryKey[:]), err
}

func (plan invocationPlan) complete(ctx context.Context, store idempotency.Store, result invocationResult) json.RawMessage {
	if plan.definition.ReadOnly || result.status == "unknown" {
		return plan.outcome(result.status, result.httpStatus, result.data, "")
	}
	receipt, _ := json.Marshal(map[string]any{"operationId": plan.definition.OperationID, "status": result.status, "httpStatus": result.httpStatus, "readOnly": false, "replayed": true, "resultOmitted": true, "data": result.data})
	err := store.Complete(ctx, plan.command, plan.digest, idempotency.Replay{Status: result.httpStatus, ContentType: "application/json", Body: receipt})
	if err != nil {
		return plan.outcome("unknown", http.StatusServiceUnavailable, nil, "操作已返回，但命令回执未能确认持久化；请查询业务状态，不要新建命令重试。")
	}
	return plan.outcome(result.status, result.httpStatus, result.data, "")
}

func (plan invocationPlan) outcome(status string, httpStatus int, data any, message string) json.RawMessage {
	return outcome(plan.definition.OperationID, plan.definition.ReadOnly, status, httpStatus, data, message)
}
