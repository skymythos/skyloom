package agentconversation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
)

func (s *Store) databasePath() string {
	return filepath.Join(s.root, "conversations.sqlite")
}

func (s *Store) journalDataPath() string {
	return filepath.Join(s.root, journalFileName)
}

// validateJournalLocation 在打开前收回 Store 的符号链接边界。
// sessionjournal 允许 symlink alias，但 Store 合同只接受存储目录内的普通文件；
// 权威日志、稳定锁文件和 Rewrite 临时文件都不能把读写引到 root 之外。
func (s *Store) validateJournalLocation() error {
	journalPath := s.journalDataPath()
	for _, path := range []string{journalPath, filepath.Join(s.root, journalLockName)} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return ErrInvalid
		}
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return err
	}
	tempPrefix := "." + journalFileName + ".rewrite-"
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), tempPrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return ErrInvalid
		}
	}
	return nil
}

// openJournal 打开权威日志。打开前只读确认 owner，避免组件恢复（截断+sync）
// 先修改另一 owner 的文件；sessionjournal 在 <path>.lock 上持有稳定 flock，
// 跨 Rewrite 的 rename 和句柄切换保持排他，因此这里不再需要额外锁文件。
func (s *Store) openJournal(ctx context.Context) error {
	if err := s.preflightJournalOwner(); err != nil {
		return err
	}
	j, err := sessionjournal.Open(s.journalDataPath(), sessionjournal.Options{DisableGroupWait: true})
	if err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	s.journalHandle = j
	if j.NextSequence() == 0 {
		return nil
	}
	meta, err := readJournalMeta(j)
	if err != nil {
		_ = s.closeJournalResources()
		return err
	}
	if meta.Kind != "baseline" {
		_ = s.closeJournalResources()
		return fmt.Errorf("%w: journal does not start with a baseline", ErrUnavailable)
	}
	if meta.Owner != s.owner {
		_ = s.closeJournalResources()
		return ErrForbidden
	}
	return nil
}

func (s *Store) closeJournalResources() error {
	if s.journalHandle == nil {
		return nil
	}
	err := s.journalHandle.Close()
	s.journalHandle = nil
	return err
}

// prepareJournalProjection 清除上次进程遗留的捕获行和 capture 触发器，
// 避免 schema 初始化/backfill 被重复日志化。
func (s *Store) prepareJournalProjection(ctx context.Context) error {
	if err := ensureJournalCaptureSchema(ctx, s.db); err != nil {
		return err
	}
	if err := clearJournalChanges(ctx, s.db); err != nil {
		return err
	}
	return dropCaptureTriggers(ctx, s.db)
}

// restoreJournalProjection 依据 SQLite 水位决定无需处理、尾部重放或全量重建。
// Rewrite 会重置序号并产生新 generation；rename 成功但 SQLite 新水位未提交时，
// generation 不同，按日志中的完整 baseline 全量重建。同代水位越过日志尾部
// 说明权威日志被截断/丢帧，必须 fail closed，不能重放更短日志静默丢已确认事实。
func (s *Store) restoreJournalProjection(ctx context.Context) (bool, error) {
	j := s.journalHandle
	next := j.NextSequence()
	cp, err := readJournalCheckpoint(ctx, s.db)
	if err != nil {
		return false, err
	}
	if next == 0 {
		if cp.generation != "" {
			return false, fmt.Errorf("%w: journal truncated after generation %s", ErrUnavailable, cp.generation)
		}
		return false, s.writeJournalBaseline(ctx, j)
	}
	meta, err := readJournalMeta(j)
	if err != nil {
		return false, err
	}
	if meta.Owner != s.owner {
		return false, ErrForbidden
	}
	if cp.generation == meta.Generation {
		return s.restoreSameGeneration(ctx, j, cp, next)
	}
	return s.replayFromBaseline(ctx, j)
}

func (s *Store) restoreSameGeneration(ctx context.Context, j *sessionjournal.Journal, cp journalCheckpoint, next uint64) (bool, error) {
	end, err := journalApplied(next)
	if err != nil {
		return false, err
	}
	if cp.applied >= end {
		return false, fmt.Errorf("%w: applied watermark %d beyond journal %d for generation %s",
			ErrUnavailable, cp.applied, next, cp.generation)
	}
	if cp.applied >= 0 && cp.baseline >= 0 && cp.applied >= cp.baseline {
		if cp.applied == end-1 {
			return false, nil
		}
		if err = dropAllTriggers(ctx, s.db); err != nil {
			return false, err
		}
		return true, s.replayJournal(ctx, j, uint64(cp.applied+1), cp.generation, cp.baseline)
	}
	return s.replayFromBaseline(ctx, j)
}

func (s *Store) replayFromBaseline(ctx context.Context, j *sessionjournal.Journal) (bool, error) {
	info, err := findCompleteBaseline(j)
	if err != nil {
		return false, err
	}
	if info.owner != "" && info.owner != s.owner {
		return false, ErrForbidden
	}
	if !info.found {
		return false, fmt.Errorf("%w: journal has no complete baseline", ErrUnavailable)
	}
	if err = dropAllTriggers(ctx, s.db); err != nil {
		return false, err
	}
	return true, s.replayJournal(ctx, j, 0, info.generation, info.end)
}

func (s *Store) writeJournalBaseline(ctx context.Context, j *sessionjournal.Journal) error {
	generation, err := newJournalID()
	if err != nil {
		return err
	}
	payloads, err := buildJournalBaseline(ctx, s.db, s.db, s.owner, generation)
	if err != nil {
		return err
	}
	positions, err := j.Rewrite(payloads)
	if err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	applied := int64(-1)
	if len(positions) > 0 {
		applied, err = journalApplied(positions[len(positions)-1].Sequence)
		if err != nil {
			return err
		}
	}
	return updateJournalCheckpoint(ctx, s.db, journalCheckpoint{generation: generation, applied: applied, baseline: applied})
}

func (s *Store) installJournalProjection(ctx context.Context) error {
	return installCaptureTriggers(ctx, s.db)
}
