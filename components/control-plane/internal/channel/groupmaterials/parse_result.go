package groupmaterials

import (
	"context"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

var ErrRetry = errors.New("material.processing_retry")
var ErrExpired = errors.New("material.cache_expired")

// ParseResult 保留运行故障，避免将合法 PDF 的取消/超时写成不可重试的损坏回执。
func (p Parser) ParseResult(ctx context.Context, m gc.Material, body []byte) (gc.Material, error) {
	if err := ctx.Err(); err != nil {
		return m, err
	}
	m = p.Parse(ctx, m, body)
	if err := ctx.Err(); err != nil {
		return m, err
	}
	if m.FailureCode == "processing_retry" {
		return m, ErrRetry
	}
	return m, nil
}

// SourceFailure 指明实际失效材料；调用方可停止未提交任务，不通过错误字符串判断来源。
type SourceFailure struct {
	ID    string
	Cause error
}

func (e *SourceFailure) Error() string { return "material source unavailable: " + e.ID }
func (e *SourceFailure) Unwrap() error { return e.Cause }
