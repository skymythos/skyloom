package agentcli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/pelletier/go-toml/v2"
)

type skybotCommitTarget struct {
	target string
	staged string
	linkTo string
	remove bool
}

type skybotCommittedBackup struct {
	target  string
	backup  string
	existed bool
}

func applySkybotReconcile(home string, targets []skybotCLITarget, current SkybotManifest, desired skybotDesiredState, next SkybotManifest, afterCommit func() error) error {
	fusionDir, err := privateManagedDirectory(home, ".fusion")
	if err != nil {
		return err
	}
	skillDirs, err := materializeContentAddressedSkills(fusionDir, desired.skills)
	if err != nil {
		return err
	}
	stageRoot, err := os.MkdirTemp(fusionDir, ".skybot-reconcile-")
	if err != nil {
		return err
	}
	removeStage := true
	defer func() {
		if removeStage {
			_ = os.RemoveAll(stageRoot)
		}
	}()
	commitTargets, err := stageSkybotTargets(stageRoot, targets, current, desired, skillDirs)
	if err != nil {
		return err
	}
	manifestStage := filepath.Join(stageRoot, "skybot-manifest.json")
	rawManifest, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(manifestStage, append(rawManifest, '\n'), 0o600); err != nil {
		return err
	}
	commitTargets = append(commitTargets, skybotCommitTarget{
		target: filepath.Join(fusionDir, "skybot-manifest.json"),
		staged: manifestStage,
	})
	err = commitSkybotTargets(stageRoot, commitTargets, afterCommit)
	if IsInstallationRollbackFailure(err) {
		removeStage = false
	}
	if err == nil {
		pruneUnusedSkillDigests(filepath.Join(fusionDir, "installed-skills"), desired.skills)
	}
	return err
}

func materializeContentAddressedSkills(fusionDir string, skills map[string]skybotSkillSpec) (map[string]string, error) {
	if len(skills) == 0 {
		return map[string]string{}, nil
	}
	storeDir, err := privateManagedDirectory(fusionDir, "installed-skills")
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(storeDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	result := make(map[string]string, len(skills))
	for _, spec := range skills {
		relDir := filepath.Join(spec.digest, spec.name)
		if err := writeSkillSpecToRoot(root, relDir, spec.files); err != nil {
			return nil, err
		}
		result[spec.name] = filepath.Join(storeDir, relDir)
	}
	return result, nil
}

func writeSkillSpecToRoot(root *os.Root, dir string, files []installationSkillFile) error {
	for _, file := range files {
		if err := writeSingleSkillFileToRoot(root, dir, file); err != nil {
			return err
		}
	}
	return nil
}

func writeSingleSkillFileToRoot(root *os.Root, dir string, file installationSkillFile) error {
	if !filepath.IsLocal(file.Path) {
		return errors.New("invalid installed Skill file path")
	}
	target := filepath.Join(dir, file.Path)
	if err := ensureRootSubdirs(root, filepath.Dir(target)); err != nil {
		return err
	}
	decoded, err := base64.StdEncoding.DecodeString(file.ContentBase64)
	if err != nil {
		return err
	}
	mode := normalizeSkillFileMode(file.Mode)
	info, statErr := root.Lstat(target)
	if statErr == nil {
		return syncExistingRootSkillFile(root, info, target, decoded, mode)
	}
	if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	return root.WriteFile(target, decoded, mode)
}

func normalizeSkillFileMode(raw uint32) os.FileMode {
	if os.FileMode(raw) == 0o700 {
		return 0o700
	}
	return 0o600
}

func syncExistingRootSkillFile(root *os.Root, info os.FileInfo, target string, decoded []byte, mode os.FileMode) error {
	existing, readErr := root.ReadFile(target)
	if !info.Mode().IsRegular() || readErr != nil || !bytes.Equal(existing, decoded) {
		return fmt.Errorf("installed Skill digest collision at %s", target)
	}
	if info.Mode().Perm() == mode {
		return nil
	}
	return root.Chmod(target, mode)
}

func ensureRootSubdirs(root *os.Root, dir string) error {
	clean := filepath.Clean(dir)
	if clean == "." || clean == "" {
		return nil
	}
	current := ""
	for _, part := range splitRelPath(clean) {
		current = filepath.Join(current, part)
		info, err := root.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			if mkErr := root.Mkdir(current, 0o700); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
				return mkErr
			}
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("unsafe Skill store directory")
		}
	}
	return nil
}

func splitRelPath(path string) []string {
	var parts []string
	for path != "." && path != "" {
		parts = append(parts, filepath.Base(path))
		path = filepath.Dir(path)
	}
	for left, right := 0, len(parts)-1; left < right; left, right = left+1, right-1 {
		parts[left], parts[right] = parts[right], parts[left]
	}
	return parts
}

func stageSkybotTargets(stageRoot string, targets []skybotCLITarget, current SkybotManifest, desired skybotDesiredState, skillDirs map[string]string) ([]skybotCommitTarget, error) {
	var result []skybotCommitTarget
	for idx, target := range targets {
		var err error
		result, err = appendTargetSkillOps(result, target, current, desired, skillDirs)
		if err != nil {
			return nil, err
		}
		configFile, ok := installationMCPConfigFile[target.homeKey]
		if !ok {
			continue
		}
		stagedPath := filepath.Join(stageRoot, fmt.Sprintf("mcp-%d-%s", idx, configFile))
		if err := stageReconciledMCPFile(target.homeKey, filepath.Join(target.dir, configFile), stagedPath, current.ManagedMCPServers, desired.mcpServers); err != nil {
			return nil, err
		}
		result = append(result, skybotCommitTarget{
			target: filepath.Join(target.dir, configFile),
			staged: stagedPath,
		})
	}
	return result, nil
}

func appendTargetSkillOps(result []skybotCommitTarget, target skybotCLITarget, current SkybotManifest, desired skybotDesiredState, skillDirs map[string]string) ([]skybotCommitTarget, error) {
	skillsRoot := filepath.Join(target.dir, "skills")
	for _, oldSkill := range current.ManagedSkills {
		if _, keep := desired.skills[oldSkill]; !keep {
			result = append(result, skybotCommitTarget{
				target: filepath.Join(skillsRoot, oldSkill),
				remove: true,
			})
		}
	}
	for name, absContentDir := range skillDirs {
		relTarget, err := filepath.Rel(skillsRoot, absContentDir)
		if err != nil {
			return nil, err
		}
		result = append(result, skybotCommitTarget{
			target: filepath.Join(skillsRoot, name),
			linkTo: relTarget,
		})
	}
	return result, nil
}

func readRootFileOrNil(sourcePath string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(sourcePath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(filepath.Base(sourcePath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func stageReconciledMCPFile(homeKey, sourcePath, stagedPath string, managedOld []string, desired map[string]mcpServer) error {
	if homeKey == "CODEX_HOME" {
		return stageReconciledCodexTOML(sourcePath, stagedPath, managedOld, desired)
	}
	return stageReconciledJSONMCP(homeKey, sourcePath, stagedPath, managedOld, desired)
}

func stageReconciledCodexTOML(sourcePath, stagedPath string, managedOld []string, desired map[string]mcpServer) error {
	base, err := readRootFileOrNil(sourcePath)
	if err != nil {
		return err
	}
	document := map[string]any{}
	if len(base) > 0 {
		if err := toml.Unmarshal(base, &document); err != nil {
			return fmt.Errorf("decode Codex configuration: %w", err)
		}
	}
	updateTOMLMCPTable(document, managedOld, desired)
	encoded, err := toml.Marshal(document)
	if err != nil {
		return err
	}
	if len(encoded) > 0 {
		var verify map[string]any
		if err := toml.Unmarshal(encoded, &verify); err != nil {
			return err
		}
	}
	return os.WriteFile(stagedPath, encoded, 0o600)
}

func updateTOMLMCPTable(document map[string]any, managedOld []string, desired map[string]mcpServer) {
	existing, _ := document["mcp_servers"].(map[string]any)
	if existing == nil {
		existing = map[string]any{}
	}
	for _, oldName := range managedOld {
		if _, keep := desired[oldName]; !keep {
			delete(existing, oldName)
		}
	}
	for name, server := range desired {
		existing[name] = tomlMCPValue(server)
	}
	if len(existing) == 0 {
		delete(document, "mcp_servers")
		return
	}
	document["mcp_servers"] = existing
}

func tomlMCPValue(server mcpServer) map[string]any {
	value := map[string]any{}
	if server.URL != "" {
		value["url"] = server.URL
		if len(server.Headers) > 0 {
			value["http_headers"] = server.Headers
		}
		return value
	}
	value["command"] = server.Command
	value["args"] = server.Args
	if len(server.Env) > 0 {
		value["env"] = server.Env
	}
	return value
}

func stageReconciledJSONMCP(homeKey, sourcePath, stagedPath string, managedOld []string, desired map[string]mcpServer) error {
	base, err := readRootFileOrNil(sourcePath)
	if err != nil {
		return err
	}
	if len(base) == 0 {
		base = []byte("{}")
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(base, &settings); err != nil {
		return fmt.Errorf("decode %s MCP configuration: %w", homeKey, err)
	}
	if settings == nil {
		settings = map[string]json.RawMessage{}
	}
	if err := updateJSONMCPMap(settings, homeKey, managedOld, desired); err != nil {
		return err
	}
	output, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	output = append(output, '\n')
	if !json.Valid(output) {
		return errors.New("staged JSON MCP configuration is invalid")
	}
	return os.WriteFile(stagedPath, output, 0o600)
}

func updateJSONMCPMap(settings map[string]json.RawMessage, homeKey string, managedOld []string, desired map[string]mcpServer) error {
	existing := map[string]json.RawMessage{}
	if raw := settings["mcpServers"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &existing); err != nil {
			return err
		}
	}
	for _, oldName := range managedOld {
		if _, keep := desired[oldName]; !keep {
			delete(existing, oldName)
		}
	}
	for name, server := range desired {
		encoded, err := encodeMCPServerForCLI(homeKey, server)
		if err != nil {
			return err
		}
		existing[name] = encoded
	}
	encodedServers, err := json.Marshal(existing)
	if err != nil {
		return err
	}
	settings["mcpServers"] = encodedServers
	return nil
}

func commitSkybotTargets(stageRoot string, targets []skybotCommitTarget, afterCommit func() error) error {
	committed := make([]skybotCommittedBackup, 0, len(targets))
	fail := func(cause error) error {
		if rollbackErr := rollbackSkybotCommitted(committed); rollbackErr != nil {
			return &installationRollbackError{cause: cause, rollback: rollbackErr}
		}
		return cause
	}
	for idx, target := range targets {
		if err := applySingleSkybotTarget(stageRoot, idx, target, &committed); err != nil {
			return fail(err)
		}
	}
	if afterCommit != nil {
		if err := afterCommit(); err != nil {
			return fail(err)
		}
	}
	return nil
}

func rollbackSkybotCommitted(committed []skybotCommittedBackup) error {
	var rollbackErr error
	for _, item := range slices.Backward(committed) {
		if err := os.RemoveAll(item.target); err != nil && rollbackErr == nil {
			rollbackErr = err
		}
		if !item.existed {
			continue
		}
		if err := os.Rename(item.backup, item.target); err != nil && rollbackErr == nil {
			rollbackErr = err
		}
	}
	return rollbackErr
}

func applySingleSkybotTarget(stageRoot string, idx int, target skybotCommitTarget, committed *[]skybotCommittedBackup) error {
	if err := os.MkdirAll(filepath.Dir(target.target), 0o700); err != nil {
		return err
	}
	backup := filepath.Join(stageRoot, fmt.Sprintf("backup-%d", idx))
	item := skybotCommittedBackup{target: target.target, backup: backup}
	if _, err := os.Lstat(target.target); err == nil {
		item.existed = true
		if err := os.Rename(target.target, backup); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	*committed = append(*committed, item)
	if target.remove {
		return nil
	}
	if target.linkTo != "" {
		return os.Symlink(target.linkTo, target.target)
	}
	return os.Rename(target.staged, target.target)
}

func pruneUnusedSkillDigests(installedRoot string, desired map[string]skybotSkillSpec) {
	entries, err := os.ReadDir(installedRoot)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for _, spec := range desired {
		keep[spec.digest] = true
	}
	for _, entry := range entries {
		if !keep[entry.Name()] {
			_ = os.RemoveAll(filepath.Join(installedRoot, entry.Name()))
		}
	}
}
