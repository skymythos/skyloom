package agentconversation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
)

const (
	journalFileName        = "session.journal"
	journalLockName        = "session.journal.lock"
	journalStateTable      = "session_journal_state"
	journalChangesTable    = "session_journal_changes"
	journalInternalPrefix  = "session_journal_"
	journalPayloadVersion  = 1
	journalMaxPayloadBytes = 12 << 20
	journalMaxBatchBytes   = 48 << 20
	journalMaxBaselineRows = 4096
	journalFinishTimeout   = 5 * time.Second
)

// journalCheckpoint 是 SQLite 投影已应用的权威日志水位。
// 每次正常提交在同一 SQLite 事务内推进 applied；generation 区分重写后的新日志。
type journalCheckpoint struct {
	generation string
	applied    int64
	baseline   int64
}

type journalBindingMode uint8

const (
	journalBindingInit journalBindingMode = iota
	journalBindingActive
	journalBindingRewriting
	journalBindingClosed
)

// journalBinding 把 driver 提交边界和权威日志连接起来。
// commitMu 同时串行化“append + SQLite commit”，保证日志顺序与投影提交顺序一致，
// 也让 Close/Compaction 能排空在途提交而不产生未日志化的成功写。
type journalBinding struct {
	instance string
	mu       sync.Mutex
	mode     journalBindingMode
	journal  *sessionjournal.Journal
	poisoned error

	commitMu sync.Mutex

	// beforeProjectionCommit 只由同包测试注入，用于模拟日志已持久化但投影提交失败。
	beforeProjectionCommit func() error
}

func newJournalBinding() *journalBinding {
	return &journalBinding{instance: rand.Text()}
}

func (b *journalBinding) check() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.poisoned != nil {
		return errors.Join(ErrUnavailable, b.poisoned)
	}
	if b.mode == journalBindingClosed {
		return errors.Join(ErrUnavailable, sessionjournal.ErrClosed)
	}
	return nil
}

// journaling 表示写语句必须进入 journal 提交流程。Rewriting 期间也必须进入，
// 先在 commitMu 上等待压缩完成，再按新 generation 记录，不能绕过日志直接提交。
func (b *journalBinding) journaling() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return (b.mode == journalBindingActive || b.mode == journalBindingRewriting) && b.poisoned == nil
}

// prepareCommit 获取提交串行锁。j == nil 表示初始化阶段（不做日志化）或只读事务。
func (b *journalBinding) prepareCommit() (func(), *sessionjournal.Journal, error) {
	b.commitMu.Lock()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.poisoned != nil {
		b.commitMu.Unlock()
		return nil, nil, errors.Join(ErrUnavailable, b.poisoned)
	}
	if b.mode == journalBindingClosed {
		b.commitMu.Unlock()
		return nil, nil, errors.Join(ErrUnavailable, sessionjournal.ErrClosed)
	}
	if b.mode != journalBindingActive {
		return b.commitMu.Unlock, nil, nil
	}
	return b.commitMu.Unlock, b.journal, nil
}

func (b *journalBinding) enable(j *sessionjournal.Journal) {
	b.commitMu.Lock()
	defer b.commitMu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.journal = j
	b.mode = journalBindingActive
	b.poisoned = nil
}

// closeBinding 阻止新的提交并返回需要关闭的日志句柄。
func (b *journalBinding) closeBinding() *sessionjournal.Journal {
	b.commitMu.Lock()
	defer b.commitMu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	j := b.journal
	b.journal = nil
	b.mode = journalBindingClosed
	return j
}

// beginRewrite 排空在途提交后进入不透传日志的内部维护模式。
func (b *journalBinding) beginRewrite() (*sessionjournal.Journal, func(*sessionjournal.Journal), error) {
	b.commitMu.Lock()
	b.mu.Lock()
	if b.poisoned != nil {
		b.mu.Unlock()
		b.commitMu.Unlock()
		return nil, nil, errors.Join(ErrUnavailable, b.poisoned)
	}
	if b.mode != journalBindingActive || b.journal == nil {
		b.mu.Unlock()
		b.commitMu.Unlock()
		return nil, nil, errors.Join(ErrUnavailable, sessionjournal.ErrClosed)
	}
	old := b.journal
	b.mode = journalBindingRewriting
	b.journal = nil
	b.mu.Unlock()
	release := func(next *sessionjournal.Journal) {
		b.mu.Lock()
		b.journal = next
		b.mode = journalBindingActive
		b.mu.Unlock()
		b.commitMu.Unlock()
	}
	return old, release, nil
}

func (b *journalBinding) fail(err error) {
	if err == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.poisoned == nil {
		b.poisoned = err
	}
}

func (b *journalBinding) commitHook() func() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.beforeProjectionCommit
}

type journalExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func readJournalCheckpoint(ctx context.Context, q queryer) (journalCheckpoint, error) {
	var cp journalCheckpoint
	err := q.QueryRowContext(ctx, `SELECT generation,applied,baseline FROM `+journalStateTable+` WHERE id=1`).
		Scan(&cp.generation, &cp.applied, &cp.baseline)
	if errors.Is(err, sql.ErrNoRows) {
		return journalCheckpoint{applied: -1, baseline: -1}, nil
	}
	if err != nil {
		return journalCheckpoint{}, err
	}
	return cp, nil
}

func updateJournalCheckpoint(ctx context.Context, q journalExecer, cp journalCheckpoint) error {
	_, err := q.ExecContext(ctx, `INSERT INTO `+journalStateTable+`(id,generation,applied,baseline) VALUES(1,?,?,?)
		ON CONFLICT(id) DO UPDATE SET generation=excluded.generation,applied=excluded.applied,baseline=excluded.baseline`,
		cp.generation, cp.applied, cp.baseline)
	return err
}

// journalApplied 把权威日志序号转换为 SQLite 水位；序号超出 int64 时 fail closed。
func journalApplied(sequence uint64) (int64, error) {
	if sequence > math.MaxInt64 {
		return 0, fmt.Errorf("%w: journal sequence overflow", ErrUnavailable)
	}
	return int64(sequence), nil
}
