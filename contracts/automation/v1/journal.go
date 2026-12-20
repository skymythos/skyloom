package automation

import (
	"encoding/json"
	"errors"

	executionrun "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

const (
	// RunJournalVersionV1 为历史 RunJournal 格式版本，读取与导入必须持续兼容。
	RunJournalVersionV1 = 1
	// RunJournalVersion 是当前 RunJournal 格式版本（v2 支持 NodeResult.Wait 外部长等待检查点）。
	RunJournalVersion = 2
)

// RunJournal 是 Worker 导出的一个 Run 的完整 journal。
// Control Plane 保存它，所以磁盘为空的 Worker 可以导入它并继续这个 Run。
// Run.Projection 只有产品投影和请求摘要。它不含临时凭据：
// MCP 地址和请求头、环境值和下载令牌在每次派发时重新渲染。
type RunJournal struct {
	Version int              `json:"version"`
	Run     executionrun.Run `json:"run"`
}

// ErrInvalidRunJournal 表示 journal 的版本、身份或状态不能导出或导入。
var ErrInvalidRunJournal = errors.New("invalid Automation run journal")

// RunJournalPath 是 Worker 导出和导入一个 Run journal 的路径。
func RunJournalPath(id string) string { return "/automation/runs/" + id + "/journal" }

// JournalStatus 报告这个状态的 Run 能否导出或导入 journal。
// 只有不在执行的 Run 可以：waiting 和终态。running 和 canceling 的 Run 仍有写入者。
func JournalStatus(status string) bool {
	switch status {
	case StatusWaiting, "succeeded", "failed", "canceled":
		return true
	}
	return false
}

// Validate 检查版本（向后兼容 v1）、Run 身份和状态，并检查没有仍在执行的 Attempt 以及合法的 ExternalWait。
func (j RunJournal) Validate() error {
	if (j.Version != RunJournalVersionV1 && j.Version != RunJournalVersion) ||
		!MatchRunID(j.Run.RunID) || j.Run.WorkspaceID == "" || j.Run.Kind == "" || j.Run.PlanDigest == "" {
		return ErrInvalidRunJournal
	}
	if !JournalStatus(j.Run.Status) || len(j.Run.Projection) == 0 {
		return ErrInvalidRunJournal
	}
	for _, attempt := range j.Run.Attempts {
		if attempt.Status == "running" {
			return ErrInvalidRunJournal
		}
	}
	return j.validateProjectionWaits()
}

func (j RunJournal) validateProjectionWaits() error {
	var projected struct {
		Run struct {
			Nodes []NodeResult `json:"nodes"`
		} `json:"run"`
	}
	if err := json.Unmarshal(j.Run.Projection, &projected); err != nil {
		return ErrInvalidRunJournal
	}
	for _, node := range projected.Run.Nodes {
		if node.Wait == nil {
			continue
		}
		if j.Version < RunJournalVersion {
			return ErrInvalidRunJournal
		}
		if err := node.Wait.Validate(); err != nil {
			return err
		}
	}
	return nil
}
