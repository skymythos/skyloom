package localconnector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	JobStateWaitingOnline = "waiting_online"
	JobStateRunning       = "running"
	JobStateSucceeded     = "succeeded"
	JobStateFailed        = "failed"
	JobStateCancelled     = "cancelled"

	defaultJobLeaseTTL     = 45 * time.Second
	defaultJobPollInterval = 15 * time.Second
	defaultJobRPCTimeout   = 15 * time.Second
)

var (
	ErrJobConflict = errors.New("local-connector job arguments conflict")
	ErrJobNotFound = errors.New("local-connector job not found")
)

type turnLifetimeKey struct{}

// WithTurnLifetime 将上层 Turn 生命周期上下文绑定到工具调用上，用于区分单次调用断开与真正 Turn 取消。
func WithTurnLifetime(ctx, turnCtx context.Context) context.Context {
	if ctx == nil || turnCtx == nil {
		return ctx
	}
	return context.WithValue(ctx, turnLifetimeKey{}, turnCtx)
}

func turnCanceled(callCtx context.Context) bool {
	if turnCtx, ok := callCtx.Value(turnLifetimeKey{}).(context.Context); ok && turnCtx != nil {
		return turnCtx.Err() != nil
	}
	return callCtx.Err() != nil
}

func turnDoneChannel(callCtx context.Context) <-chan struct{} {
	if turnCtx, ok := callCtx.Value(turnLifetimeKey{}).(context.Context); ok && turnCtx != nil {
		return turnCtx.Done()
	}
	return nil
}

// Job 表示控制面持久化记录的本机命令执行作业。
type Job struct {
	JobID          string
	UserID         string
	WorkspaceID    string
	ConversationID string
	TurnID         string
	DirectoryID    string
	Command        string
	Args           []string
	ArgsSHA256     string
	State          string
	ExitCode       int
	StdoutTail     string
	StderrTail     string
	ErrorMessage   string
	Revision       uint64
	LeaseUntil     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ExecuteJobRequest 描述控制面发起或重附着本机持久命令的请求。
type ExecuteJobRequest struct {
	UserID         string
	WorkspaceID    string
	ConversationID string
	TurnID         string
	SourceCallID   string
	DirectoryID    string
	Command        string
	Args           []string
}

// JobResult 为持久命令收敛后的最终输出。
type JobResult struct {
	JobID    string `json:"jobId"`
	ExitCode int    `json:"exitCode"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

// JobStatusPayload 与本机守护进程上报的作业快照协议字段保持严格一致。
type JobStatusPayload struct {
	JobID           string `json:"jobId"`
	WorkspaceID     string `json:"workspaceId"`
	Command         string `json:"command"`
	ArgsSHA256      string `json:"argsSha256"`
	State           string `json:"state"`
	ExitCode        int    `json:"exitCode"`
	StdoutTail      string `json:"stdoutTail"`
	StderrTail      string `json:"stderrTail"`
	ErrorMessage    string `json:"errorMessage,omitempty"`
	PID             int    `json:"pid,omitempty"`
	UpdatedAtUnixNs int64  `json:"updatedAtUnixNs"`
}

// IsTerminalJobState 判断作业是否已经进入不可回退的终态。
func IsTerminalJobState(state string) bool {
	switch state {
	case JobStateSucceeded, JobStateFailed, JobStateCancelled:
		return true
	default:
		return false
	}
}

func validJobState(state string) bool {
	switch state {
	case JobStateWaitingOnline, JobStateRunning, JobStateSucceeded, JobStateFailed, JobStateCancelled:
		return true
	default:
		return false
	}
}

// ComputeJobArgsSHA256 计算命令参数规范化摘要（与本机守护进程保持同构）。
func ComputeJobArgsSHA256(directoryID, command string, args []string) string {
	if args == nil {
		args = []string{}
	}
	raw, _ := json.Marshal(struct {
		WorkspaceID string   `json:"workspaceId"`
		Command     string   `json:"command"`
		Args        []string `json:"args"`
	}{WorkspaceID: directoryID, Command: command, Args: args})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ComputeJobID 根据用户、Turn 与模型调用 ID 生成确定的 64 位小写十六进制作业 ID。
func ComputeJobID(userID, turnID, sourceCallID, fallbackArgsSHA256 string) string {
	effectiveID := strings.TrimSpace(sourceCallID)
	if effectiveID == "" {
		effectiveID = "auto:" + fallbackArgsSHA256
	}
	sum := sha256.Sum256([]byte(userID + "\x00" + turnID + "\x00" + effectiveID))
	return hex.EncodeToString(sum[:])
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}
