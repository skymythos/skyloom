// Package safeio 提供带字节上限约束的流式读取与按行扫描辅助函数，防止无界 ReadAll 引发内存溢出以及默认 64KB Scanner 截断长行。
package safeio

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
)

const (
	// DefaultMaxBodyBytes 是控制面与运行时常规请求/响应体的默认读取上限（4 MiB）。
	DefaultMaxBodyBytes int64 = 4 << 20
	// MaxControlResponseBytes 是常规控制面/遥测 JSON 响应的推荐读取上限（1 MiB）。
	MaxControlResponseBytes int64 = 1 << 20
	// DefaultMaxLineBytes 是行扫描器默认允许的单行最大字节数（4 MiB）。
	DefaultMaxLineBytes = 4 << 20
	// DefaultScannerInitialBytes 是行扫描器的初始缓冲区大小（64 KiB）。
	DefaultScannerInitialBytes = 64 << 10
)

// ErrLimitExceeded 在输入字节数或单行长度超过指定上限时返回。
var ErrLimitExceeded = errors.New("safeio: read limit exceeded")

// ReadAllLimit 从 r 读取最多 maxBytes 字节；若输入超过 maxBytes，则返回带 ErrLimitExceeded 的错误而不分配整块超大内存。
func ReadAllLimit(r io.Reader, maxBytes int64) ([]byte, error) {
	if r == nil {
		return nil, errors.New("safeio: nil reader")
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("safeio: maxBytes must be positive (%d)", maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w (limit %d bytes)", ErrLimitExceeded, maxBytes)
	}
	return data, nil
}

// ReadPrefix 从 r 最多读取 maxBytes 字节（常用于错误日志摘录），超出部分安全丢弃且不返回超限错误。
func ReadPrefix(r io.Reader, maxBytes int64) ([]byte, error) {
	if r == nil {
		return nil, errors.New("safeio: nil reader")
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("safeio: maxBytes must be positive (%d)", maxBytes)
	}
	return io.ReadAll(io.LimitReader(r, maxBytes))
}

// NewLineScanner 构造带显式单行上限的 bufio.Scanner，避免 stdlib 默认 64 KiB 上限在长 JSONL/SSE 行上静默中断。
func NewLineScanner(r io.Reader, maxLineBytes int) *bufio.Scanner {
	if maxLineBytes <= 0 {
		maxLineBytes = DefaultMaxLineBytes
	}
	initCap := min(DefaultScannerInitialBytes, maxLineBytes)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, initCap), maxLineBytes)
	return scanner
}

// ReadLineLimit 从 bufio.Reader 读取单行并限制累计字节数不超过 maxLineBytes（含换行符）；超限时返回 ErrLimitExceeded。
func ReadLineLimit(r *bufio.Reader, maxLineBytes int) ([]byte, error) {
	if r == nil {
		return nil, errors.New("safeio: nil bufio reader")
	}
	if maxLineBytes <= 0 {
		maxLineBytes = DefaultMaxLineBytes
	}
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		out = append(out, frag...)
		if len(out) > maxLineBytes {
			return nil, fmt.Errorf("%w (line limit %d bytes)", ErrLimitExceeded, maxLineBytes)
		}
		if err == nil {
			return bytes.Clone(out), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(out) == 0 {
				return nil, io.EOF
			}
			return bytes.Clone(out), nil
		}
		return nil, err
	}
}
