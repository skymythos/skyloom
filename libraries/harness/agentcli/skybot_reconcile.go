package agentcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

var (
	// ErrSkybotReconcileStaleRevision 表示收到了低于当前已应用版本的过期对账请求。
	ErrSkybotReconcileStaleRevision = errors.New("stale skybot capability reconcile revision")
	// ErrSkybotSkillConflict 表示待安装的 Skill 与系统保留前缀或用户非受管目录冲突。
	ErrSkybotSkillConflict = errors.New("skybot skill name conflicts with existing entry")
	skybotReconcileMu      sync.Mutex
)

const skybotManifestRelPath = ".fusion/skybot-manifest.json"

// SkybotManifest 记录当前运行目录由 SkyBot 托管写入的 Skill 与 MCP 账本。
type SkybotManifest struct {
	Revision          uint64                             `json:"revision"`
	AppliedDigest     string                             `json:"appliedDigest"`
	Status            artifactruntime.InstallationStatus `json:"status"`
	ErrorCode         string                             `json:"errorCode,omitempty"`
	UpdatedAt         time.Time                          `json:"updatedAt"`
	ManagedSkills     []string                           `json:"managedSkills,omitempty"`
	ManagedMCPServers []string                           `json:"managedMCPServers,omitempty"`
}

type skybotDesiredState struct {
	skills     map[string]skybotSkillSpec
	mcpServers map[string]mcpServer
}

type skybotSkillSpec struct {
	name   string
	digest string
	files  []installationSkillFile
}

type skybotCLITarget struct {
	homeKey string
	dir     string
}

// ReadSkybotManifest 读取运行目录下的 SkyBot 对账账本；文件尚不存在时返回零值。
func ReadSkybotManifest(home string) (SkybotManifest, error) {
	if !filepath.IsAbs(home) {
		return SkybotManifest{}, errors.New("skybot manifest home must be absolute")
	}
	root, err := os.OpenRoot(home)
	if errors.Is(err, os.ErrNotExist) {
		return SkybotManifest{}, nil
	}
	if err != nil {
		return SkybotManifest{}, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(skybotManifestRelPath)
	if errors.Is(err, os.ErrNotExist) {
		return SkybotManifest{}, nil
	}
	if err != nil {
		return SkybotManifest{}, err
	}
	var manifest SkybotManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return SkybotManifest{}, err
	}
	return manifest, nil
}

// ReconcileSkybotCapabilities 将声明式的 SkyBot 已安装能力快照原子同步到所有受管原生 CLI。
func ReconcileSkybotCapabilities(home string, request artifactruntime.ReconcileRequest, environment map[string]string) (SkybotManifest, error) {
	return ReconcileSkybotCapabilitiesWithCommit(home, request, environment, nil)
}

// ReconcileSkybotCapabilitiesWithCommit 在保持原子备份与回滚边界的同时允许注入额外提交钩子。
func ReconcileSkybotCapabilitiesWithCommit(home string, request artifactruntime.ReconcileRequest, environment map[string]string, afterCommit func() error) (SkybotManifest, error) {
	if !filepath.IsAbs(home) {
		return SkybotManifest{}, errors.New("skybot reconcile home must be absolute")
	}
	if _, err := artifactruntime.EncodeReconcileRequest(request); err != nil {
		return SkybotManifest{}, err
	}
	skybotReconcileMu.Lock()
	defer skybotReconcileMu.Unlock()

	current, err := ReadSkybotManifest(home)
	if err != nil {
		return SkybotManifest{}, err
	}
	if current.Revision > 0 && request.Revision < current.Revision {
		return SkybotManifest{}, ErrSkybotReconcileStaleRevision
	}
	if current.Revision == request.Revision && current.AppliedDigest == request.DesiredDigest && current.Status == artifactruntime.InstallationInstalled {
		return current, nil
	}
	return reconcilePreparedSkybotCapabilities(home, current, request, environment, afterCommit)
}

func reconcilePreparedSkybotCapabilities(
	home string,
	current SkybotManifest,
	request artifactruntime.ReconcileRequest,
	environment map[string]string,
	afterCommit func() error,
) (SkybotManifest, error) {
	targets, err := resolveSkybotCLITargets(home, environment)
	if err != nil {
		return SkybotManifest{}, err
	}
	desired, err := buildSkybotDesiredState(request.Payload)
	if err != nil {
		return SkybotManifest{}, err
	}
	if err := validateSkybotTargets(home, targets, desired, current.ManagedSkills); err != nil {
		return SkybotManifest{}, err
	}
	nextManifest := SkybotManifest{
		Revision:          request.Revision,
		AppliedDigest:     request.DesiredDigest,
		Status:            artifactruntime.InstallationInstalled,
		UpdatedAt:         time.Now().UTC(),
		ManagedSkills:     sortedSkillNames(desired.skills),
		ManagedMCPServers: sortedMCPNames(desired.mcpServers),
	}
	if err := applySkybotReconcile(home, targets, current, desired, nextManifest, afterCommit); err != nil {
		return SkybotManifest{}, err
	}
	return nextManifest, nil
}

func resolveSkybotCLITargets(home string, environment map[string]string) ([]skybotCLITarget, error) {
	seen := map[string]bool{}
	var targets []skybotCLITarget
	for _, entry := range agentruntime.All() {
		candidates := []string{}
		if explicit := strings.TrimSpace(environment[entry.HomeEnv]); explicit != "" {
			candidates = append(candidates, explicit)
		}
		defaultDir := filepath.Join(home, entry.Home)
		if info, err := os.Lstat(defaultDir); err == nil && info.IsDir() {
			candidates = append(candidates, defaultDir)
		}
		for _, candidate := range candidates {
			clean := filepath.Clean(candidate)
			if seen[clean] {
				continue
			}
			if err := validateManagedCLIHome(home, clean); err != nil {
				return nil, err
			}
			seen[clean] = true
			targets = append(targets, skybotCLITarget{homeKey: entry.HomeEnv, dir: clean})
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("artifact configuration has no configured native Agent CLI")
	}
	return targets, nil
}

func buildSkybotDesiredState(payload artifactruntime.Payload) (skybotDesiredState, error) {
	state := skybotDesiredState{
		skills:     map[string]skybotSkillSpec{},
		mcpServers: map[string]mcpServer{},
	}
	for _, config := range payload.Configurations {
		switch config.Binding.Kind {
		case "skill":
			if err := addDesiredSkill(state.skills, config); err != nil {
				return skybotDesiredState{}, err
			}
		case "mcp":
			if err := addDesiredMCP(state.mcpServers, config); err != nil {
				return skybotDesiredState{}, err
			}
		default:
			return skybotDesiredState{}, errors.New("unsupported installation artifact kind")
		}
	}
	return state, nil
}

func addDesiredSkill(skills map[string]skybotSkillSpec, config artifactruntime.Configuration) error {
	name := canonicalSkillName(config)
	if !runtimeNamePattern.MatchString(name) || isReservedSkillName(name) {
		return ErrSkybotSkillConflict
	}
	if _, exists := skills[name]; exists {
		return fmt.Errorf("duplicate Skill %q", name)
	}
	files, err := decodeInstallationSkillFiles(config.Content)
	if err != nil {
		return err
	}
	digest := config.SourceDigest
	if digest == "" {
		digest = config.Digest
	}
	skills[name] = skybotSkillSpec{name: name, digest: digest, files: files}
	return nil
}

func addDesiredMCP(servers map[string]mcpServer, config artifactruntime.Configuration) error {
	decoded, err := decodeMCPServers(config.Content, config.MCPGateway)
	if err != nil {
		return err
	}
	baseName := strings.TrimSpace(config.Name)
	if len(decoded) == 1 && baseName != "" {
		for _, server := range decoded {
			return insertDesiredMCPServer(servers, baseName, server)
		}
	}
	for rawName, server := range decoded {
		targetName := rawName
		if baseName != "" {
			targetName = baseName + "-" + rawName
		}
		if err := insertDesiredMCPServer(servers, targetName, server); err != nil {
			return err
		}
	}
	return nil
}

func insertDesiredMCPServer(servers map[string]mcpServer, targetName string, server mcpServer) error {
	if !runtimeNamePattern.MatchString(targetName) || isReservedMCPName(targetName) {
		return fmt.Errorf("invalid MCP server name %q", targetName)
	}
	if _, exists := servers[targetName]; exists {
		return fmt.Errorf("duplicate MCP server %q", targetName)
	}
	servers[targetName] = server
	return nil
}

func canonicalSkillName(config artifactruntime.Configuration) string {
	if name := strings.TrimSpace(config.Name); name != "" {
		return name
	}
	raw := strings.TrimSpace(config.Binding.ID)
	var b strings.Builder
	for _, r := range raw {
		b.WriteRune(sanitizeSkillRune(r))
	}
	out := strings.Trim(b.String(), ".-_")
	if len(out) > 62 {
		return out[:62]
	}
	return out
}

func sanitizeSkillRune(r rune) rune {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return r
	case r == '.' || r == '_' || r == '-':
		return r
	default:
		return '-'
	}
}

func isReservedSkillName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "skymythos-") || strings.HasPrefix(lower, "lark-")
}

func isReservedMCPName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "skymythos-platform") || strings.HasPrefix(lower, "skymythos-project")
}

func validateSkybotTargets(home string, targets []skybotCLITarget, desired skybotDesiredState, managedSkills []string) error {
	for _, target := range targets {
		skillsRoot, err := privateManagedDirectory(target.dir, "skills")
		if err != nil {
			return err
		}
		for name := range desired.skills {
			if err := checkSkillConflict(home, skillsRoot, name, managedSkills); err != nil {
				return err
			}
		}
		configFile, ok := installationMCPConfigFile[target.homeKey]
		if !ok {
			continue
		}
		if err := ensureNonSymlinkFile(filepath.Join(target.dir, configFile)); err != nil {
			return err
		}
	}
	return nil
}

func checkSkillConflict(home, skillsRoot, name string, managedSkills []string) error {
	path := filepath.Join(skillsRoot, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if slices.Contains(managedSkills, name) {
		return nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		dest, readErr := os.Readlink(path)
		if readErr == nil {
			resolved := dest
			if !filepath.IsAbs(resolved) {
				resolved = filepath.Join(skillsRoot, resolved)
			}
			installedRoot := filepath.Join(home, ".fusion", "installed-skills") + string(filepath.Separator)
			if strings.HasPrefix(filepath.Clean(resolved), installedRoot) {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: %s", ErrSkybotSkillConflict, name)
}

func sortedSkillNames(skills map[string]skybotSkillSpec) []string {
	names := make([]string, 0, len(skills))
	for name := range skills {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
