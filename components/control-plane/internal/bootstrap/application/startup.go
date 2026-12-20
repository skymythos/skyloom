package application

import (
	"errors"
	"log/slog"
)

// startupFailure 携带一次启动失败的退出码、日志消息和日志属性，由 reportStartup 统一记日志。
type startupFailure struct {
	code    int
	message string
	err     error
	attrs   []any
}

func (f *startupFailure) Error() string {
	if f.err == nil {
		return f.message
	}
	return f.message + ": " + f.err.Error()
}

func (f *startupFailure) Unwrap() error { return f.err }

// failStartup 返回一个启动失败错误。code 和 message 必须与原来的 StartupError 退出码和日志消息相同。
func failStartup(code int, message string, err error, attrs ...any) error {
	return &startupFailure{code: code, message: message, err: err, attrs: attrs}
}

// reportStartup 为启动失败记一次日志，并把错误转换为 StartupError。
// err 为 nil 时返回 nil；err 已经是 StartupError 时原样返回。
func reportStartup(err error) error {
	if err == nil {
		return nil
	}
	failure, ok := errors.AsType[*startupFailure](err)
	if !ok {
		if _, isExit := errors.AsType[StartupError](err); isExit {
			return err
		}
		slog.Error("start Control Plane", "error", err)
		return StartupError(2)
	}
	args := failure.attrs
	if failure.err != nil {
		args = append([]any{"error", failure.err}, failure.attrs...)
	}
	slog.Error(failure.message, args...)
	return StartupError(failure.code)
}
