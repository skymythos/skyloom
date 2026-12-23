package agentsservice

import (
	"context"
	"errors"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// JournalStore 保存 Worker 导出的 Run journal。PostgresStore 实现它。
// Control Plane 持有的 journal 让磁盘为空的 Worker 可以继续 waiting 或终态的 Run。
type JournalStore interface {
	// UpdateRunWithJournal 与 Store.UpdateRun 相同，并在同一事务中保存 journal。
	UpdateRunWithJournal(context.Context, automation.Run, automation.RunJournal, string, uint64) error
	// GetJournal 返回 Run 最新保存的 journal。没有保存时返回 ErrNotFound。
	GetJournal(context.Context, string, string) (automation.RunJournal, error)
}

// JournalWorker 由能导出和导入 Run journal 的 Worker 实现。
type JournalWorker interface {
	ExportJournal(ctx context.Context, workspace, id string) (automation.RunJournal, error)
	ImportJournal(ctx context.Context, journal automation.RunJournal) (automation.Run, error)
}

// journalPorts 返回 journal 存储和能传输 journal 的 Worker。任一个缺少时 ok 为 false。
func (s *Service) journalPorts() (JournalStore, JournalWorker, bool) {
	worker, ok := s.Workers.(JournalWorker)
	if s.Journals == nil || !ok {
		return nil, nil, false
	}
	return s.Journals, worker, true
}

// saveObservation 保存一次 Worker 观察。Run 进入 waiting 或终态时，先从 Worker 导出 journal，
// 再在同一事务中保存观察和 journal。
// 导出失败时（包括 Worker 拒绝导出）观察不保存，下一轮核对重新观察并导出，所以两步之间崩溃是安全的。
// 例如 Control Plane 在导出后、提交前退出：Run 仍是 running，重启后的核对再导出一次。
// Sandbox 只在 journal 保存后删除，所以 waiting 或终态的 Run 总有 journal。
func (s *Service) saveObservation(ctx, callCtx context.Context, run automation.Run, expectedStatus string, expectedGeneration uint64) error {
	if err := s.writeObservationFacts(ctx, run); err != nil {
		return err
	}
	journals, worker, ok := s.journalPorts()
	if !ok || !automation.JournalStatus(run.Status) {
		return s.Store.UpdateRun(ctx, run, expectedStatus, expectedGeneration)
	}
	journal, err := worker.ExportJournal(callCtx, run.WorkspaceID, run.ID)
	if err != nil {
		return err
	}
	if !journalMatches(run, journal) {
		return ErrConflict
	}
	return journals.UpdateRunWithJournal(ctx, run, journal, expectedStatus, expectedGeneration)
}

// journalMatches 报告 journal 是否正好是这次观察的 Run：同一身份、状态、代次、写入者和序号。
// 不一致表示 Worker 在两次读取之间变化，下一轮核对重试。
func journalMatches(run automation.Run, journal automation.RunJournal) bool {
	value := journal.Run
	if journal.Validate() != nil || value.RunID != run.ID || value.WorkspaceID != run.WorkspaceID || value.Status != run.Status {
		return false
	}
	return value.ExecutionGeneration == runGeneration(run) && value.WriterEpoch == run.WriterEpoch && value.Sequence == run.Sequence
}

// recoverOnWorker 请 Worker 恢复 Run。Worker 没有这个 Run 时（例如它丢失了磁盘），
// 先导入 Control Plane 保存的同一代次 journal，再请求一次。
// 没有保存的 journal，或保存的 journal 属于其他代次时，返回 Worker 的 ErrNotFound。
// 例如 Run 在第 2 代执行时 Worker 丢失磁盘：保存的是第 1 代 journal，不能用它恢复第 2 代。
// 导入后、恢复前崩溃是安全的：恢复命令仍待处理，重试时 Worker 已有这个 Run，或再导入一次。
func (s *Service) recoverOnWorker(ctx context.Context, request automation.ExecuteRequest) (automation.Run, error) {
	observed, err := s.Workers.Recover(ctx, request)
	journals, worker, ok := s.journalPorts()
	if !ok || !errors.Is(err, ErrNotFound) {
		return observed, err
	}
	journal, readErr := journals.GetJournal(ctx, request.Revision.Definition.WorkspaceID, request.RunID)
	if errors.Is(readErr, ErrNotFound) || (readErr == nil && journal.Run.ExecutionGeneration != request.ExpectedGeneration) {
		return observed, err
	}
	if readErr != nil {
		return automation.Run{}, readErr
	}
	if _, err = worker.ImportJournal(ctx, journal); err != nil {
		return automation.Run{}, err
	}
	return s.Workers.Recover(ctx, request)
}
