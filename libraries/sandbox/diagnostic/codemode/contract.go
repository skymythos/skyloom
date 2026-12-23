// Package codemode 通过宿主拥有的只读查询桥执行有界诊断程序。
// Node 能力裁剪补充已有 Sandbox 边界，不提供 OS 隔离。
package codemode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

// Budget 由宿主固定，不接受生成程序覆盖。
type Budget struct {
	Timeout        time.Duration
	MaxCalls       int
	MaxSourceBytes int
	MaxInputBytes  int
	MaxOutputBytes int
	MaxResultBytes int
}

func DefaultBudget() Budget {
	return Budget{Timeout: 30 * time.Second, MaxCalls: 20, MaxSourceBytes: 16 << 10,
		MaxInputBytes: 64 << 10, MaxOutputBytes: 512 << 10, MaxResultBytes: 24 << 10}
}

func (b Budget) valid() bool {
	return b.Timeout > 0 && b.Timeout <= time.Minute && within(b.MaxCalls, 100) &&
		within(b.MaxSourceBytes, 64<<10) && within(b.MaxInputBytes, 256<<10) &&
		within(b.MaxOutputBytes, 1<<20) && within(b.MaxResultBytes, 64<<10)
}

type Request struct {
	Code  string          `json:"code"`
	Input json.RawMessage `json:"input"`
}

// Query 每次调用都须核对资源授权并响应取消；底层错误仅转换成固定错误码，
// 原始错误不得传入生成程序。例如越界资源查询返回 error，不返回空的成功证据。
type Query func(context.Context, json.RawMessage) (json.RawMessage, error)
type Tools map[string]Query

type Call struct {
	ID        int             `json:"id"`
	Method    string          `json:"method"`
	Arguments json.RawMessage `json:"arguments"`
	Result    json.RawMessage `json:"result,omitempty"`
	ErrorCode string          `json:"errorCode,omitempty"`
}

// Result 携带实际执行源码和查询回执供可信宿主采集。
// 正文只能进入受权内容存储，不得复制进 Trace 属性。
type Result struct {
	// Collected 只在本次终态获得持久 ACK 后为 true，不作为正文摘要的一部分。
	Collected      bool            `json:"-"`
	Status         string          `json:"status"`
	ErrorCode      string          `json:"errorCode,omitempty"`
	Value          json.RawMessage `json:"result,omitempty"`
	SourceCode     string          `json:"sourceCode"`
	SourceDigest   string          `json:"sourceDigest"`
	RuntimeVersion string          `json:"runtimeVersion,omitempty"`
	CompiledCode   string          `json:"compiledCode,omitempty"`
	CompiledDigest string          `json:"compiledDigest,omitempty"`
	Calls          []Call          `json:"calls,omitempty"`
	StartedAt      time.Time       `json:"startedAt"`
	FinishedAt     time.Time       `json:"finishedAt"`
}

func Digest(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

func validate(request Request, tools Tools, budget Budget) error {
	if !budget.valid() || len(request.Code) == 0 || len(request.Code) > budget.MaxSourceBytes ||
		len(request.Input) > budget.MaxInputBytes || !json.Valid(request.Input) || len(tools) > 32 {
		return errors.New("invalid diagnostic program or budget")
	}
	for name, query := range tools {
		if !validToolName(name) || query == nil {
			return errors.New("invalid diagnostic query capability")
		}
	}
	return nil
}

func within(value, maximum int) bool { return value > 0 && value <= maximum }

var sdkToolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

func validToolName(name string) bool {
	switch name {
	case "then", "constructor", "prototype", "__proto__":
		return false
	default:
		return sdkToolName.MatchString(name)
	}
}
