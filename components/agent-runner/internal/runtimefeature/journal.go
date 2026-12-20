package runtimefeature

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	contract "github.com/SkyMythos-ai/fusion-harness/libraries/harness/runtimefeature"
)

func (m *Manager) restore() error {
	raw, err := os.ReadFile(m.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(raw, &m.journal); err != nil {
			return err
		}
		if m.journal.Status.ID != contract.Browser || m.journal.Status.Revision == 0 {
			return ErrInvalid
		}
	} else {
		m.journal = journal{Status: contract.Status{ID: contract.Browser, Revision: 1, Mode: contract.ModeHeadless}, Desired: "absent"}
	}
	// 旧版 state.json 没有 mode；恢复时按 headless 解释而不是拒绝已存在的合法缓存。
	if m.journal.Status.Mode == "" {
		m.journal.Status.Mode = contract.ModeHeadless
	} else if !contract.ValidMode(m.journal.Status.Mode) {
		return ErrInvalid
	}
	installed := m.driver.Installed()
	m.journal.Status.Installed = installed
	m.journal.Status.Version = m.driver.Version()
	m.journal.Status.UpdatedAt = time.Now().UTC()
	m.journal.Status.State = "not_installed"
	if installed {
		m.journal.Status.State = "stopped"
		m.journal.DownloadAllowed = false
	}
	if m.journal.Desired == "running" && !installed {
		m.journal.Status.State, m.journal.Status.ErrorCode = "failed", "installation_interrupted"
	}
	return saveJournal(m.path, m.journal)
}

func saveJournal(path string, value journal) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeAtomic(path, raw)
}

func writeAtomic(path string, raw []byte) (result error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".feature-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.Remove(file.Name()); !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}()
	if _, err = file.Write(raw); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
