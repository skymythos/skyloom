package harness

import (
	"errors"
	"os"
	"strings"
)

// EnvStatelessCloudRunner 标记云端 E2B 沙箱以零 SQLite 纯执行手模式运行（对话/群投影/归档权威均在控制面 PG+S3）。
// 工作台内 git worktree Project Thread 不受影响。
const EnvStatelessCloudRunner = "FUSION_RUNNER_STATELESS_CLOUD"

// ErrLocalSQLiteForbiddenInCloudMode 在零 SQLite 云端手模式下阻止打开任何沙盒本地 SQLite 数据库。
var ErrLocalSQLiteForbiddenInCloudMode = errors.New("fusion-harness: local SQLite persistence is disabled in stateless cloud mode")

// IsStatelessCloudMode 判断当前 Runner 进程是否运行在零 SQLite 云端执行手模式。
func IsStatelessCloudMode(lookup func(string) (string, bool)) bool {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	raw, ok := lookup(EnvStatelessCloudRunner)
	return ok && strings.EqualFold(strings.TrimSpace(raw), "true")
}

// GuardCloudNoSQLite 在云端纯执行手模式下拦截任何本地 SQLite 打开动作（conversations/projection/metadata/execution）。
func GuardCloudNoSQLite(lookup func(string) (string, bool), dbName string) error {
	if !IsStatelessCloudMode(lookup) {
		return nil
	}
	switch strings.TrimSpace(dbName) {
	case "conversations.sqlite", "projection.sqlite", "metadata-archive.sqlite3", "execution.db":
		return ErrLocalSQLiteForbiddenInCloudMode
	default:
		return ErrLocalSQLiteForbiddenInCloudMode
	}
}
