package agentconversation

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessionjournal"
	"golang.org/x/sync/semaphore"
	"modernc.org/sqlite"
)

type templateFile struct {
	name string
	data []byte
}

var storeTemplate = struct {
	once  sync.Once
	files []templateFile
	epoch string
	err   error
}{}

func buildStoreTemplate() {
	rawDir, err := os.MkdirTemp("", "fusion-store-template-*")
	if err != nil {
		storeTemplate.err = err
		return
	}
	defer func() { _ = os.RemoveAll(rawDir) }()

	tmplDir, err := filepath.EvalSymlinks(rawDir)
	if err != nil {
		storeTemplate.err = err
		return
	}
	tmplStore, err := Open(tmplDir, "owner")
	if err != nil {
		storeTemplate.err = err
		return
	}
	epoch := tmplStore.sourceEpoch
	if _, err = tmplStore.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		_ = tmplStore.Close()
		storeTemplate.err = fmt.Errorf("checkpoint template: %w", err)
		return
	}
	if err = tmplStore.Close(); err != nil {
		storeTemplate.err = fmt.Errorf("close template: %w", err)
		return
	}

	entries, err := os.ReadDir(tmplDir)
	if err != nil {
		storeTemplate.err = err
		return
	}
	var files []templateFile
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasSuffix(name, ".lock") {
			continue
		}
		if strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm") {
			info, statErr := entry.Info()
			if statErr != nil || info.Size() == 0 {
				continue
			}
			storeTemplate.err = fmt.Errorf("non-empty sqlite sidecar %s after checkpoint", name)
			return
		}
		data, readErr := os.ReadFile(filepath.Join(tmplDir, name))
		if readErr != nil {
			storeTemplate.err = readErr
			return
		}
		files = append(files, templateFile{name: name, data: data})
	}
	storeTemplate.files = files
	storeTemplate.epoch = epoch
}

func openTestFromTemplate(t *testing.T) *Store {
	t.Helper()
	if err := registerConversationListTime(); err != nil {
		t.Fatal(err)
	}
	storeTemplate.once.Do(buildStoreTemplate)
	if storeTemplate.err != nil {
		t.Fatalf("build store template: %v", storeTemplate.err)
	}

	root := canonicalTemp(t)
	for _, f := range storeTemplate.files {
		if err := os.WriteFile(filepath.Join(root, f.name), f.data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	j, err := sessionjournal.Open(filepath.Join(root, journalFileName), sessionjournal.Options{
		DisableGroupWait: true,
		UnsafeNoSync:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	connector, err := sqlite.NewConnector(filepath.Join(root, "conversations.sqlite"))
	if err != nil {
		_ = j.Close()
		t.Fatal(err)
	}
	wake := newStateChangeWake()
	binding := newJournalBinding()
	db := sql.OpenDB(stateConnector{Connector: connector, wake: wake, journal: binding})
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA busy_timeout=5000`, `PRAGMA foreign_keys=ON`, `PRAGMA journal_mode=WAL`, `PRAGMA synchronous=OFF`,
	} {
		if _, err = db.ExecContext(t.Context(), pragma); err == nil {
			continue
		}
		_ = db.Close()
		_ = j.Close()
		t.Fatal(err)
	}
	binding.enable(j)
	return &Store{
		db:            db,
		stateChanges:  wake,
		owner:         "owner",
		root:          root,
		journal:       binding,
		journalHandle: j,
		threadMu:      semaphore.NewWeighted(1),
		sourceEpoch:   storeTemplate.epoch,
	}
}
