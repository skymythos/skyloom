package agentsession

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func prepareManagerConfig(cfg Config) (Config, error) {
	cfg.Root, cfg.OwnerID = filepath.Clean(cfg.Root), strings.TrimSpace(cfg.OwnerID)
	if cfg.OwnerID == "" || cfg.Generation == 0 || len(cfg.Commands) == 0 {
		return cfg, errors.New("agent session identity, authoritative generation, and commands are required")
	}
	if err := validateManagerCommands(cfg.Commands); err != nil {
		return cfg, err
	}
	if cfg.MaxLiveSessions <= 0 {
		cfg.MaxLiveSessions = 8
	}
	if cfg.MaxSidecarSessions <= 0 {
		cfg.MaxSidecarSessions = 2
	}
	for _, directory := range []struct{ name, label string }{{".agent-sessions", "session metadata"}, {".agent-sidecars", "sidecar"}} {
		if err := prepareManagerDirectory(cfg.Root, directory.name, directory.label); err != nil {
			return cfg, err
		}
	}
	if err := cleanupOrphanedSidecars(cfg.Root); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (m *Manager) restoreMetadata() error {
	if info, err := os.Stat(m.statePath()); err == nil && info.Size() > maxMetadataBytes {
		return errors.New("agent session metadata limit exceeded")
	}
	data, err := os.ReadFile(m.statePath())
	if err == nil {
		if json.Unmarshal(data, &m.state) != nil {
			return errors.New("agent session metadata is corrupt")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if m.state.Conversations == nil {
		m.state.Conversations = map[string]*conversation{}
	}
	if m.state.Turns == nil {
		m.state.Turns = map[string]*turn{}
	}
	for _, t := range m.state.Turns {
		m.restoreTurn(t)
	}

	return nil
}

func validateManagerCommands(commands map[string][]string) error {
	for id, argv := range commands {
		if id == "" || len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
			return errors.New("invalid agent session command")
		}
	}
	return nil
}

func prepareManagerDirectory(root, name, label string) error {
	path := filepath.Join(root, name)
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe agent %s directory", label)
	}
	return nil
}

func (m *Manager) restoreTurn(t *turn) {
	if t.ExternalEvents {
		if t.Status == "running" || t.Status == "permission" {
			t.Status = "ambiguous"
		}
		return
	}
	if t.Status == "pruned" {
		t.Events = []agentbotv1.Event{{Sequence: 1, Kind: "failed", ErrorCode: "replay_expired", Text: "Completed Turn event history has expired"}}
		return
	}
	if loadErr := m.loadTurnEvents(t); loadErr != nil && (t.Status == "completed" || t.Status == "failed") {
		t.Status = "pruned"
		t.Events = []agentbotv1.Event{{Sequence: 1, Kind: "failed", ErrorCode: "replay_expired", Text: "Completed Turn event history has expired"}}
	}
	if t.Status == "running" || t.Status == "permission" {
		t.Status = "ambiguous"
		ev := agentbotv1.Event{Sequence: uint64(len(t.Events) + 1), Kind: "failed", ErrorCode: "ambiguous_recovery", Text: "Turn completion is unknown after development environment restart"}
		_ = m.appendTurnEvent(t, ev)
		t.Events = append(t.Events, ev)
	}
}
