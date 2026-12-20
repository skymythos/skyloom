package agentcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// Materialize writes only managed, non-secret native CLI configuration and
// returns environment variables for the current Development Environment process.
func Materialize(home string, plan Plan, registry *Registry) (map[string]string, error) {
	if !filepath.IsAbs(home) || registry == nil {
		return nil, errInvalidPlan
	}
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	root, err := privateManagedDirectory(home, ".fusion", "agent-cli")
	if err != nil {
		return nil, fmt.Errorf("create managed Agent CLI directory: %w", err)
	}
	result := make(map[string]string)
	for _, entry := range plan.Entries {
		adapter, ok := registry.Adapter(entry.CLI)
		if !ok || !supports(adapter.Protocols(), entry.Protocol) {
			return nil, fmt.Errorf("Agent CLI %q does not support protocol %q", entry.CLI, entry.Protocol)
		}
		configuration, err := adapter.Configure(entry)
		if err != nil {
			return nil, fmt.Errorf("configure Agent CLI %q: %w", entry.CLI, err)
		}
		directory, err := privateManagedDirectory(root, entry.CLI, entry.Generation)
		if err != nil {
			return nil, fmt.Errorf("create Agent CLI %q directory: %w", entry.CLI, err)
		}
		if err := preserveCLIFiles(directory, entry.CLI, configuration.Files); err != nil {
			return nil, err
		}
		if _, known := agentruntime.Get(entry.CLI); known {
			if err := systemskills.Install(directory, entry.CLI); err != nil {
				return nil, fmt.Errorf("materialize default system Skills: %w", err)
			}
		}
		if err := writeConfiguration(directory, configuration); err != nil {
			return nil, fmt.Errorf("materialize Agent CLI %q: %w", entry.CLI, err)
		}
		for name, value := range configuration.Environment {
			if !envPattern.MatchString(name) || value != "${CONFIG_DIR}" {
				return nil, errors.New("invalid Agent CLI adapter environment")
			}
			if _, collision := result[name]; collision {
				return nil, fmt.Errorf("Agent CLI environment collision %q", name)
			}
			result[name] = directory
		}
	}
	return result, nil
}

func supports(protocols []string, expected string) bool {
	for _, protocol := range protocols {
		if protocol == expected {
			return true
		}
	}
	return false
}

func preserveCLIFiles(directory, cli string, files []File) error {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for index := range files {
		if !agentruntime.PreservesConfiguration(cli, files[index].Path) {
			continue
		}
		existing, readErr := root.ReadFile(files[index].Path)
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return readErr
		}
		merged, parseErr := agentruntime.MergePreservedConfiguration(cli, files[index].Path, existing, files[index].Content)
		if parseErr != nil {
			return fmt.Errorf("preserve %s MCP configuration: %w", cli, parseErr)
		}
		files[index].Content = merged
	}
	return nil
}

func privateManagedDirectory(root string, parts ...string) (string, error) {
	current := root
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(current, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", errors.New("managed Agent CLI path is not a directory")
		}
		if err := os.Chmod(current, 0o700); err != nil {
			return "", err
		}
	}
	return current, nil
}

func writeConfiguration(directory string, configuration Configuration) error {
	if len(configuration.Files) == 0 {
		return errors.New("Agent CLI adapter did not provide configuration files")
	}
	seen := make(map[string]struct{}, len(configuration.Files))
	files := append([]File(nil), configuration.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	for _, file := range files {
		clean := filepath.Clean(file.Path)
		if file.Path == "" || filepath.IsAbs(file.Path) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean != file.Path || len(file.Content) > MaxPlanBytes {
			return errors.New("invalid Agent CLI adapter file")
		}
		if _, exists := seen[clean]; exists {
			return errors.New("duplicate Agent CLI adapter file")
		}
		seen[clean] = struct{}{}
		filename := filepath.Join(directory, clean)
		if filepath.Dir(filename) != directory {
			return errors.New("nested Agent CLI adapter paths are not supported")
		}
		if info, err := os.Lstat(filename); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("Agent CLI configuration target is a symlink")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := replacePrivateFile(filename, file.Content); err != nil {
			return err
		}
	}
	return nil
}

func replacePrivateFile(filename string, content []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(filename), ".fusion-agent-cli-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer func() { _ = os.Remove(temporaryName) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, filename)
}
