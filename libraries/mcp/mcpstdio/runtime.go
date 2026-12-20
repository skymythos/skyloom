// Package mcpstdio 校验用户沙箱执行的 MCP 显式命令及其瞬态个人环境。
package mcpstdio

import (
	"errors"
	"maps"
	"slices"
	"strings"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// Server 仅用于私有运行配置；Env 不得进入发布内容、能力锁或事件。
type Server struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env,omitempty"`
}

// Keys 返回确定排序的环境键，不包含个人值。
func Keys(env map[string]string) []string { return slices.Sorted(maps.Keys(env)) }

// Validate 不执行命令；限制字段并拒绝不适合原生配置文件的控制字符。
func Validate(server Server) error {
	if err := runnerv1.ValidateStdioCommand(server.Command, server.Args, Keys(server.Env)); err != nil {
		return err
	}
	for _, value := range server.Env {
		if len(value) > 8192 || strings.ContainsAny(value, "\x00\r\n") {
			return errors.New("invalid stdio MCP environment value")
		}
	}
	return nil
}

// Match 要求运行配置与授权锁的命令、参数、环境键完全一致，值仅在本次运行注入。
func Match(server Server, lock runnerv1.StdioMCPLock) error {
	if server.Command != lock.Command || !slices.Equal(server.Args, lock.Args) || !slices.Equal(Keys(server.Env), lock.EnvKeys) {
		return errors.New("stdio MCP configuration cannot replace its frozen command or environment keys")
	}
	return Validate(server)
}
