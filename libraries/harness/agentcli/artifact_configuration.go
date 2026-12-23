package agentcli

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/pelletier/go-toml/v2"
)

var runtimeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// ValidateArtifactConfiguration applies the same strict content contract used
// by the Sandbox materializer before the control plane allocates a machine.
func ValidateArtifactConfiguration(payload artifactruntime.Payload) error {
	if _, err := artifactruntime.Encode(payload); err != nil {
		return fmt.Errorf("invalid artifact configuration payload: %w", err)
	}
	seenMCPServers := map[string]bool{}
	for _, configuration := range payload.Configurations {
		switch configuration.Binding.Kind {
		case "skill":
			if _, err := decodeSkillFiles(configuration.Content); err != nil {
				return fmt.Errorf("decode Skill artifact %q: %w", configuration.Binding.ID, err)
			}
		case "mcp":
			servers, err := decodeMCPServers(configuration.Content, configuration.MCPGateway)
			if err != nil {
				return fmt.Errorf("decode MCP artifact %q: %w", configuration.Binding.ID, err)
			}
			for name := range servers {
				if seenMCPServers[name] {
					return fmt.Errorf("duplicate MCP server %q", name)
				}
				seenMCPServers[name] = true
			}
		case "agent":
			return errors.New("A2A Agent artifact cannot be materialized as a native Agent CLI profile")
		default:
			return errors.New("unsupported artifact configuration kind")
		}
	}
	return nil
}

func ValidateInstallationConfiguration(payload artifactruntime.Payload) error {
	if _, err := artifactruntime.EncodeInstallationPayload(payload); err != nil {
		return err
	}
	seenMCPServers := map[string]bool{}
	for _, configuration := range payload.Configurations {
		switch configuration.Binding.Kind {
		case "skill":
			if _, err := decodeInstallationSkillFiles(configuration.Content); err != nil {
				return err
			}
		case "mcp":
			servers, err := decodeMCPServers(configuration.Content, configuration.MCPGateway)
			if err != nil {
				return err
			}
			for name := range servers {
				if seenMCPServers[name] {
					return fmt.Errorf("duplicate MCP server %q", name)
				}
				seenMCPServers[name] = true
			}
		default:
			return errors.New("unsupported installation artifact kind")
		}
	}
	return nil
}

type installationSkillFile struct {
	Path, ContentBase64 string
	Mode                uint32
}

func decodeInstallationSkillFiles(raw json.RawMessage) ([]installationSkillFile, error) {
	var value struct {
		Files []struct {
			Path          string `json:"path"`
			Content       string `json:"content,omitempty"`
			ContentBase64 string `json:"contentBase64,omitempty"`
			Mode          uint32 `json:"mode,omitempty"`
		} `json:"files"`
	}
	if err := decodeExact(raw, &value); err != nil || len(value.Files) == 0 || len(value.Files) > 256 {
		return nil, errors.New("must contain installation files")
	}
	result := make([]installationSkillFile, 0, len(value.Files))
	seen := map[string]bool{}
	for _, file := range value.Files {
		clean := filepath.Clean(file.Path)
		if file.Path == "" || !filepath.IsLocal(file.Path) || clean != file.Path || seen[file.Path] || (file.Content != "" && file.ContentBase64 != "") {
			return nil, errors.New("invalid installation Skill file")
		}
		content := []byte(file.Content)
		if file.ContentBase64 != "" {
			decoded, err := base64.StdEncoding.DecodeString(file.ContentBase64)
			if err != nil {
				return nil, errors.New("invalid installation Skill content")
			}
			content = decoded
		}
		mode := file.Mode
		if mode == 0 {
			mode = 0o600
		}
		if mode != 0o600 && mode != 0o700 {
			return nil, errors.New("invalid installation Skill mode")
		}
		result = append(result, installationSkillFile{Path: file.Path, ContentBase64: base64.StdEncoding.EncodeToString(content), Mode: mode})
		seen[file.Path] = true
	}
	return result, nil
}

func writeInstallationSkill(cliHome string, binding artifactruntime.Binding, files []installationSkillFile) error {
	digest := sha256.Sum256([]byte(binding.ID + "\x00" + binding.Version))
	name := "fusion-" + fmt.Sprintf("%x", digest[:12])
	root, err := privateManagedDirectory(cliHome, "skills")
	if err != nil {
		return err
	}
	directory, err := privateManagedDirectory(root, name)
	if err != nil {
		return err
	}
	for _, file := range files {
		content, _ := base64.StdEncoding.DecodeString(file.ContentBase64)
		filename := filepath.Join(directory, file.Path)
		if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
			return err
		}
		if err := replacePrivateFile(filename, content); err != nil {
			return err
		}
		if err := os.Chmod(filename, os.FileMode(file.Mode)); err != nil {
			return err
		}
	}
	return nil
}

var (
	artifactSkillHomeKeys     = []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "DSH_HOME", "PI_CODING_AGENT_DIR", "QWEN_HOME"}
	installationHomeKeys      = []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "QWEN_HOME"}
	installationMCPConfigFile = map[string]string{"CODEX_HOME": "config.toml", "CLAUDE_CONFIG_DIR": ".claude.json", "QWEN_HOME": "settings.json"}
)

// MaterializeArtifactConfiguration applies the short-lived artifact payload to
// the native CLI homes created by Materialize. It never writes to
// a caller's ordinary home directory and accepts only locally consumable MCP
// and Skill artifacts; an A2A Agent Card is not a native CLI profile.
func MaterializeArtifactConfiguration(home string, payload artifactruntime.Payload, environment map[string]string) error {
	if !filepath.IsAbs(home) {
		return errors.New("artifact configuration home must be absolute")
	}
	if err := ValidateArtifactConfiguration(payload); err != nil {
		return err
	}
	if !hasAnyCLIHome(environment, artifactSkillHomeKeys) {
		return errors.New("artifact configuration has no configured native Agent CLI")
	}
	mcpServers, err := collectMaterializedArtifacts(payload, environment)
	if err != nil {
		return err
	}
	if len(mcpServers) == 0 {
		return nil
	}
	return writeMaterializedMCPServers(environment, mcpServers)
}

func hasAnyCLIHome(environment map[string]string, keys []string) bool {
	for _, key := range keys {
		if environment[key] != "" {
			return true
		}
	}
	return false
}

func collectMaterializedArtifacts(payload artifactruntime.Payload, environment map[string]string) (map[string]mcpServer, error) {
	mcpServers := make(map[string]mcpServer)
	for _, configuration := range payload.Configurations {
		switch configuration.Binding.Kind {
		case "skill":
			files, err := decodeSkillFiles(configuration.Content)
			if err != nil {
				return nil, fmt.Errorf("decode Skill artifact %q: %w", configuration.Binding.ID, err)
			}
			if err := forEachCLIHome(artifactSkillHomeKeys, environment, func(cliHome string) error {
				return writeSkill(cliHome, configuration.Binding, files)
			}); err != nil {
				return nil, err
			}
		case "mcp":
			if err := mergeDecodedMCPServers(mcpServers, configuration); err != nil {
				return nil, err
			}
		case "agent":
			return nil, errors.New("A2A Agent artifact cannot be materialized as a native Agent CLI profile")
		default:
			return nil, errors.New("unsupported artifact configuration kind")
		}
	}
	return mcpServers, nil
}

func forEachCLIHome(keys []string, environment map[string]string, apply func(cliHome string) error) error {
	for _, key := range keys {
		cliHome := environment[key]
		if cliHome == "" {
			continue
		}
		if err := apply(cliHome); err != nil {
			return err
		}
	}
	return nil
}

func mergeDecodedMCPServers(dst map[string]mcpServer, configuration artifactruntime.Configuration) error {
	servers, err := decodeMCPServers(configuration.Content, configuration.MCPGateway)
	if err != nil {
		return fmt.Errorf("decode MCP artifact %q: %w", configuration.Binding.ID, err)
	}
	for name, server := range servers {
		if _, exists := dst[name]; exists {
			return fmt.Errorf("duplicate MCP server %q", name)
		}
		dst[name] = server
	}
	return nil
}

func writeMaterializedMCPServers(environment map[string]string, mcpServers map[string]mcpServer) error {
	if codexHome := environment["CODEX_HOME"]; codexHome != "" {
		if err := appendCodexMCPServers(codexHome, mcpServers); err != nil {
			return err
		}
	}
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "QWEN_HOME"} {
		cliHome := environment[key]
		if cliHome == "" {
			continue
		}
		if err := mergeJSONMCPServers(key, cliHome, mcpServers, false); err != nil {
			return err
		}
	}
	return nil
}

// InstallArtifactConfiguration adds a validated payload to existing managed
// CLI configuration. Existing generated MCP servers and unrelated Skills are
// preserved; a duplicate MCP name is rejected instead of being overwritten.
func InstallArtifactConfiguration(home string, payload artifactruntime.Payload, environment map[string]string) error {
	return InstallArtifactConfigurationWithCommit(home, payload, environment, nil)
}

// InstallArtifactConfigurationWithCommit keeps target backups until commit
// succeeds, so callers can include a value-free ledger write in the rollback
// boundary without exposing staged artifact content.
func InstallArtifactConfigurationWithCommit(home string, payload artifactruntime.Payload, environment map[string]string, commit func() error) error {
	if !filepath.IsAbs(home) {
		return errors.New("artifact configuration home must be absolute")
	}
	if err := ValidateInstallationConfiguration(payload); err != nil {
		return err
	}
	if !hasAnyCLIHome(environment, installationHomeKeys) {
		return errors.New("artifact configuration has no configured native Agent CLI")
	}
	if err := validateInstallationEnvironment(home, payload, environment); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(home, ".fusion"), 0o700); err != nil {
		return err
	}
	stageRoot, err := os.MkdirTemp(filepath.Join(home, ".fusion"), ".artifact-install-")
	if err != nil {
		return err
	}
	removeStage := true
	defer func() {
		if removeStage {
			_ = os.RemoveAll(stageRoot)
		}
	}()
	stageEnvironment, err := prepareInstallStage(stageRoot, environment)
	if err != nil {
		return err
	}
	if err := installArtifactConfigurationInPlace(home, payload, stageEnvironment); err != nil {
		return err
	}
	targets := installationTargets(payload, stageEnvironment, environment)
	err = commitInstallationTargets(stageRoot, targets, commit)
	var rollbackFailure *installationRollbackError
	if errors.As(err, &rollbackFailure) {
		removeStage = false
	}
	return err
}

func validateInstallationEnvironment(home string, payload artifactruntime.Payload, environment map[string]string) error {
	hasSkill, hasMCP := payloadArtifactKinds(payload)
	for _, key := range installationHomeKeys {
		cliHome := environment[key]
		if cliHome == "" {
			continue
		}
		if err := validateManagedCLIHome(home, cliHome); err != nil {
			return err
		}
		if hasSkill {
			if _, err := privateManagedDirectory(cliHome, "skills"); err != nil {
				return err
			}
		}
		if !hasMCP {
			continue
		}
		if err := ensureNonSymlinkFile(filepath.Join(cliHome, installationMCPConfigFile[key])); err != nil {
			return err
		}
	}
	return nil
}

func payloadArtifactKinds(payload artifactruntime.Payload) (hasSkill, hasMCP bool) {
	for _, configuration := range payload.Configurations {
		hasSkill = hasSkill || configuration.Binding.Kind == "skill"
		hasMCP = hasMCP || configuration.Binding.Kind == "mcp"
	}
	return hasSkill, hasMCP
}

func ensureNonSymlinkFile(path string) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("native Agent CLI configuration is a symlink")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func prepareInstallStage(stageRoot string, environment map[string]string) (map[string]string, error) {
	stageEnvironment := map[string]string{}
	stageDirs := map[string]string{"CODEX_HOME": "codex", "CLAUDE_CONFIG_DIR": "claude", "QWEN_HOME": "qwen"}
	for _, key := range installationHomeKeys {
		cliHome := environment[key]
		if cliHome == "" {
			continue
		}
		stagedDir := filepath.Join(stageRoot, stageDirs[key])
		if err := os.MkdirAll(stagedDir, 0o700); err != nil {
			return nil, err
		}
		configFile := installationMCPConfigFile[key]
		if err := copyOptionalPrivateFile(filepath.Join(cliHome, configFile), filepath.Join(stagedDir, configFile)); err != nil {
			return nil, err
		}
		stageEnvironment[key] = stagedDir
	}
	return stageEnvironment, nil
}

func installArtifactConfigurationInPlace(home string, payload artifactruntime.Payload, environment map[string]string) error {
	servers := make(map[string]mcpServer)
	for _, configuration := range payload.Configurations {
		switch configuration.Binding.Kind {
		case "skill":
			files, err := decodeInstallationSkillFiles(configuration.Content)
			if err != nil {
				return err
			}
			if err := forEachCLIHome(installationHomeKeys, environment, func(cliHome string) error {
				return writeInstallationSkill(cliHome, configuration.Binding, files)
			}); err != nil {
				return err
			}
		case "mcp":
			values, err := decodeMCPServers(configuration.Content, configuration.MCPGateway)
			if err != nil {
				return err
			}
			for name, server := range values {
				servers[name] = server
			}
		case "agent":
			return errors.New("A2A Agent artifact cannot be materialized as a native Agent CLI profile")
		}
	}
	if len(servers) == 0 {
		return nil
	}
	return writeInstalledMCPServers(environment, servers)
}

type installationTarget struct{ staged, target string }

type installationRollbackError struct{ cause, rollback error }

func (value *installationRollbackError) Error() string {
	return fmt.Sprintf("%v; rollback failed: %v", value.cause, value.rollback)
}
func (value *installationRollbackError) Unwrap() error { return value.cause }

func IsInstallationRollbackFailure(err error) bool {
	var target *installationRollbackError
	return errors.As(err, &target)
}

func writeInstalledMCPServers(environment map[string]string, servers map[string]mcpServer) error {
	if codexHome := environment["CODEX_HOME"]; codexHome != "" {
		if err := mergeCodexMCPServers(codexHome, servers); err != nil {
			return err
		}
	}
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "QWEN_HOME"} {
		cliHome := environment[key]
		if cliHome == "" {
			continue
		}
		if err := mergeJSONMCPServers(key, cliHome, servers, true); err != nil {
			return err
		}
	}
	return nil
}

func installationTargets(payload artifactruntime.Payload, staged, target map[string]string) []installationTarget {
	result := []installationTarget{}
	hasMCP := false
	for _, configuration := range payload.Configurations {
		if configuration.Binding.Kind == "mcp" {
			hasMCP = true
			continue
		}
		if configuration.Binding.Kind != "skill" {
			continue
		}
		digest := sha256.Sum256([]byte(configuration.Binding.ID + "\x00" + configuration.Binding.Version))
		name := "fusion-" + fmt.Sprintf("%x", digest[:12])
		for _, key := range installationHomeKeys {
			if staged[key] != "" {
				result = append(result, installationTarget{filepath.Join(staged[key], "skills", name), filepath.Join(target[key], "skills", name)})
			}
		}
	}
	if hasMCP {
		for _, key := range installationHomeKeys {
			if staged[key] != "" {
				file := installationMCPConfigFile[key]
				result = append(result, installationTarget{filepath.Join(staged[key], file), filepath.Join(target[key], file)})
			}
		}
	}
	return result
}

func commitInstallationTargets(stageRoot string, targets []installationTarget, commit func() error) error {
	type committedTarget struct {
		target, backup string
		existed        bool
	}
	committed := []committedTarget{}
	rollback := func() error {
		var rollbackErr error
		for index := len(committed) - 1; index >= 0; index-- {
			item := committed[index]
			if err := os.RemoveAll(item.target); err != nil && rollbackErr == nil {
				rollbackErr = err
			}
			if item.existed {
				if err := os.Rename(item.backup, item.target); err != nil && rollbackErr == nil {
					rollbackErr = err
				}
			}
		}
		return rollbackErr
	}
	fail := func(cause error) error {
		if rollbackErr := rollback(); rollbackErr != nil {
			return &installationRollbackError{cause: cause, rollback: rollbackErr}
		}
		return cause
	}
	for index, target := range targets {
		if err := os.MkdirAll(filepath.Dir(target.target), 0o700); err != nil {
			return fail(err)
		}
		backup := filepath.Join(stageRoot, fmt.Sprintf("backup-%d", index))
		item := committedTarget{target: target.target, backup: backup}
		if _, err := os.Lstat(target.target); err == nil {
			item.existed = true
			if err := os.Rename(target.target, backup); err != nil {
				return fail(err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fail(err)
		}
		committed = append(committed, item)
		if err := os.Rename(target.staged, target.target); err != nil {
			return fail(err)
		}
	}
	if commit != nil {
		if err := commit(); err != nil {
			return fail(err)
		}
	}
	return nil
}

func validateManagedCLIHome(home, cliHome string) error {
	if !filepath.IsAbs(cliHome) {
		return errors.New("native Agent CLI home must be absolute")
	}
	relative, err := filepath.Rel(home, cliHome)
	if err != nil || !filepath.IsLocal(relative) {
		return errors.New("native Agent CLI home is outside managed home")
	}
	info, err := os.Lstat(cliHome)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("native Agent CLI home is not a managed directory")
	}
	return nil
}

func copyOptionalPrivateFile(source, destination string) error {
	content, err := os.ReadFile(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(destination, content, 0o600)
}

func mergeCodexMCPServers(codexHome string, servers map[string]mcpServer) error {
	path := filepath.Join(codexHome, "config.toml")
	base, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var parsed map[string]any
	if err := toml.Unmarshal(base, &parsed); err != nil {
		return fmt.Errorf("decode Codex configuration: %w", err)
	}
	existing, _ := parsed["mcp_servers"].(map[string]any)
	for _, name := range sortedMCPNames(servers) {
		if _, found := existing[name]; found {
			return fmt.Errorf("MCP server %q is already installed", name)
		}
	}
	var generated strings.Builder
	for _, name := range sortedMCPNames(servers) {
		server := servers[name]
		generated.WriteString("\n[mcp_servers.")
		generated.WriteString(strconv.Quote(name))
		generated.WriteString("]\n")
		if server.URL != "" {
			generated.WriteString("url = ")
			generated.WriteString(strconv.Quote(server.URL))
			generated.WriteByte('\n')
			writeTOMLMap(&generated, "http_headers", server.Headers)
		} else {
			generated.WriteString("command = ")
			generated.WriteString(strconv.Quote(server.Command))
			generated.WriteString("\nargs = [")
			for index, arg := range server.Args {
				if index > 0 {
					generated.WriteString(", ")
				}
				generated.WriteString(strconv.Quote(arg))
			}
			generated.WriteString("]\n")
			writeTOMLMap(&generated, "env", server.Env)
		}
	}
	return replacePrivateFile(path, append(base, []byte(generated.String())...))
}

type qwenMCPServer struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	HTTPURL string            `json:"httpUrl,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

func encodeMCPServerForCLI(homeKey string, server mcpServer) (json.RawMessage, error) {
	if homeKey == "QWEN_HOME" {
		return json.Marshal(qwenMCPServer{
			Command: server.Command,
			Args:    server.Args,
			Env:     server.Env,
			HTTPURL: server.URL,
			Headers: server.Headers,
		})
	}
	return json.Marshal(server)
}

func mergeJSONMCPServers(homeKey, cliHome string, servers map[string]mcpServer, rejectExisting bool) error {
	path := filepath.Join(cliHome, installationMCPConfigFile[homeKey])
	settings, existing, err := readJSONMCPSettings(homeKey, cliHome)
	if err != nil {
		return err
	}
	for name, server := range servers {
		if _, ok := existing[name]; rejectExisting && ok {
			return fmt.Errorf("MCP server %q is already installed", name)
		}
		encoded, err := encodeMCPServerForCLI(homeKey, server)
		if err != nil {
			return err
		}
		existing[name] = encoded
	}
	encoded, err := json.Marshal(existing)
	if err != nil {
		return err
	}
	settings["mcpServers"] = encoded
	output, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return replacePrivateFile(path, append(output, '\n'))
}

func readJSONMCPSettings(homeKey, cliHome string) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	root, err := os.OpenRoot(cliHome)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s MCP directory: %w", homeKey, err)
	}
	defer func() { _ = root.Close() }()
	base, err := root.ReadFile(installationMCPConfigFile[homeKey])
	if errors.Is(err, os.ErrNotExist) {
		base = []byte("{}")
	} else if err != nil {
		return nil, nil, fmt.Errorf("read %s MCP configuration: %w", homeKey, err)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(base, &settings); err != nil {
		return nil, nil, fmt.Errorf("decode %s MCP configuration: %w", homeKey, err)
	}
	existing := map[string]json.RawMessage{}
	if raw := settings["mcpServers"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &existing); err != nil {
			return nil, nil, err
		}
	}
	return settings, existing, nil
}

type artifactSkillFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func decodeSkillFiles(raw json.RawMessage) ([]artifactSkillFile, error) {
	var value struct {
		Files []artifactSkillFile `json:"files"`
	}
	if err := decodeExact(raw, &value); err != nil || len(value.Files) == 0 || len(value.Files) > 64 {
		return nil, errors.New("must contain files")
	}
	seen := make(map[string]bool, len(value.Files))
	for _, file := range value.Files {
		clean := filepath.Clean(file.Path)
		if file.Path == "" || filepath.IsAbs(file.Path) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean != file.Path || len(file.Content) > MaxPlanBytes || seen[file.Path] {
			return nil, errors.New("invalid Skill file")
		}
		seen[file.Path] = true
	}
	return value.Files, nil
}

type mcpServer struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

func decodeMCPServers(raw json.RawMessage, trustedGateway bool) (map[string]mcpServer, error) {
	var value struct {
		MCPServers map[string]mcpServer `json:"mcpServers"`
	}
	if err := decodeExact(raw, &value); err != nil || len(value.MCPServers) == 0 || len(value.MCPServers) > 32 {
		return nil, errors.New("must contain mcpServers")
	}
	for name, server := range value.MCPServers {
		if err := validateArtifactMCPServer(name, server, trustedGateway); err != nil {
			return nil, err
		}
	}
	return value.MCPServers, nil
}

func decodeExact(raw json.RawMessage, destination any) error {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON")
	}
	return nil
}

func writeSkill(cliHome string, binding artifactruntime.Binding, files []artifactSkillFile) error {
	if !filepath.IsAbs(cliHome) || binding.ID == "" || binding.Version == "" {
		return errors.New("invalid native Agent CLI Skill target")
	}
	digest := sha256.Sum256([]byte(binding.ID + "\x00" + binding.Version))
	name := "fusion-" + fmt.Sprintf("%x", digest[:12])
	root, err := privateManagedDirectory(cliHome, "skills")
	if err != nil {
		return fmt.Errorf("create native Agent CLI Skills root: %w", err)
	}
	directory := filepath.Join(root, name)
	if info, statErr := os.Lstat(directory); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("native Agent CLI Skill target is not a directory")
		}
		if err := os.RemoveAll(directory); err != nil {
			return err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	directory, err = privateManagedDirectory(root, name)
	if err != nil {
		return fmt.Errorf("create native Agent CLI Skill directory: %w", err)
	}
	for _, file := range files {
		filename := filepath.Join(directory, file.Path)
		if !strings.HasPrefix(filename, directory+string(filepath.Separator)) {
			return errors.New("invalid native Agent CLI Skill path")
		}
		if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
			return err
		}
		if err := os.Chmod(filepath.Dir(filename), 0o700); err != nil {
			return err
		}
		if err := replacePrivateFile(filename, []byte(file.Content)); err != nil {
			return err
		}
	}
	return nil
}

func appendCodexMCPServers(codexHome string, servers map[string]mcpServer) error {
	configPath := filepath.Join(codexHome, "config.toml")
	base, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("read Codex configuration: %w", err)
	}
	var document map[string]any
	if err := toml.Unmarshal(base, &document); err != nil {
		return err
	}
	existing, _ := document["mcp_servers"].(map[string]any)
	if existing == nil {
		existing = map[string]any{}
	}
	for name, server := range servers {
		value := map[string]any{}
		if server.URL != "" {
			value["url"] = server.URL
			if len(server.Headers) > 0 {
				value["http_headers"] = server.Headers
			}
		} else {
			value["command"] = server.Command
			value["args"] = server.Args
			if len(server.Env) > 0 {
				value["env"] = server.Env
			}
		}
		existing[name] = value
	}
	document["mcp_servers"] = existing
	output, err := toml.Marshal(document)
	if err != nil {
		return err
	}
	return replacePrivateFile(configPath, output)
}

func writeTOMLMap(builder *strings.Builder, name string, values map[string]string) {
	if len(values) == 0 {
		return
	}
	builder.WriteString(name)
	builder.WriteString(" = { ")
	for index, key := range sortedMapKeys(values) {
		if index > 0 {
			builder.WriteString(", ")
		}
		builder.WriteString(strconv.Quote(key))
		builder.WriteString(" = ")
		builder.WriteString(strconv.Quote(values[key]))
	}
	builder.WriteString(" }\n")
}

func sortedMCPNames(values map[string]mcpServer) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
func sortedMapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
