package agentconversation

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/safepurge"
)

func (s *Store) exportLegacyJournalIfNeeded(ctx context.Context) error {
	if s != nil && s.journalHandle != nil {
		return nil
	}
	return s.ExportJournal(ctx)
}

// cleanupJournalProjections 仅在持有 journalMu 时清理崩溃遗留的受管临时投影。
// 临时投影可由权威事件重建；非数字命名、目录和符号链接全部保留。
func (s *Store) cleanupJournalProjections() error {
	root, err := safepurge.Open(s.root)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	entries, err := safepurge.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !managedJournalProjection(entry.Name()) {
			continue
		}
		info, e := root.Lstat(entry.Name())
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if e = root.Remove(entry.Name()); e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	return safepurge.Sync(root)
}

func managedJournalProjection(name string) bool {
	if !strings.HasPrefix(name, ".events-") || !strings.HasSuffix(name, ".ndjson") {
		return false
	}
	digits := strings.TrimSuffix(strings.TrimPrefix(name, ".events-"), ".ndjson")
	if digits == "" {
		return false
	}
	for _, character := range digits {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}
