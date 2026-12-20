package mcpgateway

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
)

var localEnvironmentPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// ValidateLocalCommand 校验显式 argv；不解析 shell，也不安装或执行命令。
func ValidateLocalCommand(command string, args []string, envKeys []string) error {
	if command == "" || len(command) > 4096 || strings.IndexFunc(command, unicode.IsSpace) >= 0 || strings.ContainsAny(command, "\x00\"'`;$|&<>") || len(args) > 32 || len(envKeys) > 32 {
		return errors.New("invalid stdio MCP command")
	}
	for _, arg := range args {
		if len(arg) > 8192 || strings.ContainsRune(arg, 0) {
			return errors.New("invalid stdio MCP argument")
		}
	}
	return validateLocalEnvironmentKeys(envKeys)
}

func validateLocalEnvironmentKeys(envKeys []string) error {
	seen := map[string]bool{}
	for _, key := range envKeys {
		if !localEnvironmentPattern.MatchString(key) || seen[key] {
			return errors.New("invalid stdio MCP environment key")
		}
		seen[key] = true
	}
	return nil
}
