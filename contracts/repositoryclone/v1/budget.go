// Package repositoryclonev1 定义 Git 克隆跨执行器、传输和后台任务的总时间预算。
package repositoryclonev1

import (
	"fmt"
	"os"
	"time"
)

const (
	GitTimeout = 15 * time.Minute
	// 传输和落盘分别保留余量，不能先于 Git 的进程与目录清理结束。
	RequestTimeout     = GitTimeout + 30*time.Second
	JobTimeout         = GitTimeout + time.Minute
	TimeoutEnvironment = "FUSION_GIT_CLONE_TIMEOUT"
	TimeoutHeader      = "X-Fusion-Git-Clone-Timeout"
)

// Budget 只约束一次仓库准备；Total 覆盖所有命令及重试，不随进度重置。
// 它不表示整轮 Agent 的执行期限，也不根据 Git 是否输出日志判断失活。
type Budget struct {
	Total time.Duration
}

func DefaultBudget() Budget { return Budget{Total: GitTimeout} }

// ParseBudget 校验总时限；未配置时使用默认值，显式配置必须为正且不超过 24 小时。
func ParseBudget(total string) (Budget, error) {
	if total == "" {
		return DefaultBudget(), nil
	}
	value, err := time.ParseDuration(total)
	if err != nil || value <= 0 || value > 24*time.Hour {
		return Budget{}, fmt.Errorf("repository clone duration must be positive and at most 24h")
	}
	return Budget{Total: value}, nil
}

// LoadBudget 从当前进程的运维配置读取总预算；调用方负责将其冻结并传给远端执行器。
func LoadBudget() (Budget, error) {
	return ParseBudget(os.Getenv(TimeoutEnvironment))
}

func (b Budget) RequestTimeout() time.Duration { return b.Total + 30*time.Second }
func (b Budget) JobTimeout() time.Duration     { return b.Total + time.Minute }

// BootstrapTimeout 覆盖 Git 清理、五分钟能力物化和独立的 Runner 就绪探测。
func (b Budget) BootstrapTimeout(ready time.Duration) time.Duration {
	return b.RequestTimeout() + 5*time.Minute + ready
}
