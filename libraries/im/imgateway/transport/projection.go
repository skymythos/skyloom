// Package transport 将平台 Lark/飞书的 imgateway 合同映射到双向 gRPC。
// 业务受理与投递检查点仍由 CP 回调确认；流断开后不自动重发不确定的副作用。
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const (
	schemaVersion      = 1
	maxProjectionBytes = 2 << 20
	maxInflight        = 64
	callbackTimeout    = 30 * time.Second
)

// 空操作也使用 {}，不接受 null、未知字段、尾随值或超限载荷。
func decode(data []byte, target any) error {
	if len(data) == 0 || len(data) > maxProjectionBytes || bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return imgateway.ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return imgateway.ErrInvalid
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return imgateway.ErrInvalid
	}
	return nil
}

func encode(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil || len(data) > maxProjectionBytes {
		return nil, imgateway.ErrInvalid
	}
	return data, nil
}

type empty struct{}
type hookResult struct {
	Event   imgateway.InboundEvent
	Handled bool
}
type threadInput struct{ Provider, TenantID, ChatID, ThreadID string }
type cardRecord struct {
	Key       imgateway.ProgressKey
	MessageID string
	At        time.Time
}
type deliveryRecord struct {
	Reply    imgateway.Reply
	Delivery json.RawMessage
}
type stateReport struct {
	State string
	Error *pb.Error
}

var errorCodes = []struct {
	err  error
	code pb.ErrorCode
}{
	{context.Canceled, pb.ErrorCode_ERROR_CODE_CANCELED},
	{context.DeadlineExceeded, pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED},
	{imgateway.ErrLeaseLost, pb.ErrorCode_ERROR_CODE_LEASE_LOST},
	{imgateway.ErrThreadRebound, pb.ErrorCode_ERROR_CODE_THREAD_REBOUND},
	{imgateway.ErrForbidden, pb.ErrorCode_ERROR_CODE_FORBIDDEN},
	{imgateway.ErrConflict, pb.ErrorCode_ERROR_CODE_CONFLICT},
	{imgateway.ErrNotFound, pb.ErrorCode_ERROR_CODE_NOT_FOUND},
	{imgateway.ErrIdentityUnverified, pb.ErrorCode_ERROR_CODE_IDENTITY_UNVERIFIED},
	{imgateway.ErrInvalid, pb.ErrorCode_ERROR_CODE_INVALID},
	{imgateway.ErrUnavailable, pb.ErrorCode_ERROR_CODE_UNAVAILABLE},
}

func wireError(err error) *pb.Error {
	if err == nil {
		return nil
	}
	var rejection *imgateway.ActionRejection
	if errors.As(err, &rejection) && len(rejection.Message) <= 16000 {
		return &pb.Error{Code: pb.ErrorCode_ERROR_CODE_ACTION_REJECTION, RejectionMessage: rejection.Message}
	}
	for _, entry := range errorCodes {
		if errors.Is(err, entry.err) {
			return &pb.Error{Code: entry.code}
		}
	}
	return &pb.Error{Code: pb.ErrorCode_ERROR_CODE_UNAVAILABLE}
}

func localError(value *pb.Error) error {
	if value == nil {
		return nil
	}
	if value.Code == pb.ErrorCode_ERROR_CODE_ACTION_REJECTION && len(value.RejectionMessage) <= 16000 {
		return &imgateway.ActionRejection{Message: value.RejectionMessage}
	}
	for _, entry := range errorCodes {
		if value.Code == entry.code {
			return entry.err
		}
	}
	return imgateway.ErrUnavailable
}

// invoke 将操作固定到其合同类型，解码失败时绝不调用业务端口。
func invoke[T any](ctx context.Context, data []byte, handler func(context.Context, T) (any, error)) (any, error) {
	var input T
	if err := decode(data, &input); err != nil {
		return nil, err
	}
	return handler(ctx, input)
}

func effect[T any](ctx context.Context, data []byte, handler func(context.Context, T) error) (any, error) {
	return invoke(ctx, data, func(ctx context.Context, value T) (any, error) { return empty{}, handler(ctx, value) })
}
