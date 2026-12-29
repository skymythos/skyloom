package managed

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/safearchive"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const (
	maxSkillPackageBytes = 64 * 1024 * 1024
	packageFetchTimeout  = 30 * time.Second
	defaultSandboxPath   = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

// SkillPackageSpec describes one skill or CLI archive staged into a sandbox via control-plane fetch.
type SkillPackageSpec struct {
	Kind          string `json:"kind,omitempty"`
	Name          string `json:"name"`
	Digest        string `json:"digest,omitempty"`
	DownloadURL   string `json:"downloadUrl,omitempty"`
	DownloadToken string `json:"-"` // never persisted
}

// MCPServerSpec describes one MCP server attached to a sandbox node session.
type MCPServerSpec struct {
	Name    string            `json:"name"`
	Type    string            `json:"type,omitempty"`
	URL     string            `json:"url,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Headers map[string]string `json:"-"` // never persisted
}

// PlatformCLIAccess carries the short-lived skymythos CLI endpoint and HMAC token injected via process env only.
type PlatformCLIAccess struct {
	Endpoint string `json:"endpoint,omitempty"`
	Token    string `json:"token,omitempty"`
}

// NodeMaterializationSpec carries transient per-dispatch skills, MCP servers, Lark leases, and Git credentials.
type NodeMaterializationSpec struct {
	TaskRequirement string                         `json:"-"`
	Packages        []SkillPackageSpec             `json:"packages,omitempty"`
	MCPServers      []MCPServerSpec                `json:"mcpServers,omitempty"`
	LarkCLI         []agentbotv1.LarkCLIConnection `json:"-"` // transient user lease tokens
	GitCredentials  []agentbotv1.GitCredential     `json:"-"` // transient user Git credentials
	PlatformCLI     *PlatformCLIAccess             `json:"-"` // transient per-run skymythos CLI token
	MemorySnapshots []store.SnapshotFile           `json:"-"` // transient read-only memory snapshot files
}

func stageNodeMaterialization(
	ctx context.Context,
	opts RemoteACPOptions,
	configDir string,
	envs map[string]string,
) ([]map[string]any, error) {
	mat := opts.Node.Materialize
	if err := stageTaskRequirement(ctx, opts, configDir); err != nil {
		return nil, err
	}
	if mat == nil {
		if opts.domain == DomainSession {
			return nil, stageManagedSystemSkills(ctx, opts, configDir, envs)
		}
		return nil, nil
	}
	workDir := firstNonEmpty(opts.Node.WorkDir, "/workspace/repo")
	if err := stageSkillPackages(ctx, opts, workDir, configDir, mat.Packages, envs); err != nil {
		return nil, err
	}
	acpMCP, err := stageMCPConfiguration(ctx, opts, configDir, mat.MCPServers, envs)
	if err != nil {
		return nil, err
	}
	if err := stageLarkCLIConnections(mat.LarkCLI, envs); err != nil {
		return nil, err
	}
	stagePlatformCLIAccess(mat.PlatformCLI, envs)
	if err := stageMemorySnapshots(ctx, opts, workDir, mat.MemorySnapshots); err != nil {
		return nil, err
	}
	if err := stageManagedSystemSkills(ctx, opts, configDir, envs); err != nil {
		return nil, err
	}
	return acpMCP, nil
}

func stageMemorySnapshots(ctx context.Context, opts RemoteACPOptions, workDir string, files []store.SnapshotFile) error {
	if opts.Client == nil || len(files) == 0 {
		return nil
	}
	baseDir := path.Join(workDir, ".fusion", "memory")
	for _, file := range files {
		clean := path.Clean("/" + strings.TrimSpace(file.VirtualPath))
		if clean == "/" || strings.Contains(clean, "..") {
			continue
		}
		mount := strings.Trim(path.Clean("/"+strings.TrimSpace(file.MountAlias)), "/")
		dest := path.Join(baseDir, mount, strings.TrimPrefix(clean, "/"))
		if err := opts.Client.WriteFile(ctx, opts.Target, dest, "", strings.NewReader(file.Content)); err != nil {
			return err
		}
	}
	return nil
}

func stageSkillPackages(
	ctx context.Context,
	opts RemoteACPOptions,
	workDir, configDir string,
	packages []SkillPackageSpec,
	envs map[string]string,
) error {
	if len(packages) == 0 {
		return nil
	}
	cliBinDir := path.Join(configDir, "bin")
	hasCLIBin := false
	for _, pkg := range packages {
		isCLI, err := stageOneSkillPackage(ctx, opts, workDir, configDir, cliBinDir, pkg)
		if err != nil {
			return err
		}
		if isCLI {
			hasCLIBin = true
		}
	}
	if hasCLIBin {
		prependEnvPATH(envs, cliBinDir)
		_ = markDirectoryExecutable(ctx, opts.Client, opts.Target, cliBinDir)
	}
	return nil
}

func stageOneSkillPackage(ctx context.Context, opts RemoteACPOptions, workDir, configDir, cliBinDir string, pkg SkillPackageSpec) (bool, error) {
	if strings.TrimSpace(pkg.DownloadURL) == "" {
		return false, nil
	}
	if !safeRelativeToken(pkg.Name) {
		return false, fmt.Errorf("%w: invalid capability package name %q", ErrInvalidSpec, pkg.Name)
	}
	raw, err := fetchVerifiedPackageZip(ctx, pkg.DownloadURL, pkg.DownloadToken, pkg.Digest)
	if err != nil {
		return false, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return false, fmt.Errorf("open package %s zip: %w", pkg.Name, err)
	}
	isCLI := strings.EqualFold(strings.TrimSpace(pkg.Kind), "cli")
	return isCLI, extractPackageEntries(ctx, opts, workDir, configDir, cliBinDir, pkg.Name, isCLI, zr)
}

var packageDownloadHTTPClient = func() *http.Client {
	client := safehttp.New(packageFetchTimeout)
	client.CheckRedirect = packageDownloadCheckRedirect
	return client
}()

func fetchVerifiedPackageZip(ctx context.Context, rawURL, bearer, expectedDigest string) ([]byte, error) {
	parsedURL, err := validatePackageDownloadURL(rawURL)
	if err != nil {
		return nil, err
	}
	cacheKey, cacheable := packageCacheKey(parsedURL.String(), bearer, expectedDigest)
	if cacheable {
		if cached, ok := defaultPackageArchiveCache.get(cacheKey); ok {
			return cached, nil
		}
	}
	raw, err := downloadPackageZip(ctx, parsedURL.String(), bearer, expectedDigest)
	if err != nil {
		return nil, err
	}
	if cacheable {
		defaultPackageArchiveCache.put(cacheKey, raw)
	}
	return raw, nil
}

func downloadPackageZip(ctx context.Context, resolvedURL, bearer, expectedDigest string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, resolvedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build capability download request: %w", err)
	}
	if tok := strings.TrimSpace(bearer); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := packageDownloadHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download capability package: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("capability download failed with status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSkillPackageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSkillPackageBytes {
		return nil, fmt.Errorf("%w: capability package exceeds size limit", ErrInvalidSpec)
	}
	if want := strings.ToLower(strings.TrimSpace(expectedDigest)); want != "" {
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != want {
			return nil, fmt.Errorf("%w: capability digest mismatch got=%s want=%s", ErrInvalidSpec, got, want)
		}
	}
	return raw, nil
}

func extractPackageEntries(
	ctx context.Context,
	opts RemoteACPOptions,
	workDir, configDir, cliBinDir, pkgName string,
	isCLI bool,
	zr *zip.Reader,
) error {
	files, err := collectValidatedZipFiles(ctx, zr)
	if err != nil || len(files) == 0 {
		return err
	}
	if len(files) == 1 || strings.TrimSpace(configDir) == "" {
		for _, f := range files {
			if err := writeExtractedEntry(ctx, opts, workDir, cliBinDir, pkgName, f, isCLI); err != nil {
				return err
			}
		}
		return nil
	}
	return stagePackageTarBundle(ctx, opts, workDir, configDir, cliBinDir, pkgName, isCLI, files)
}

func collectValidatedZipFiles(ctx context.Context, zr *zip.Reader) ([]extractedPackageFile, error) {
	entries, err := safearchive.ReadZipReader(ctx, zr, safearchive.ZipLimits{
		MaxEntries:     maxSkillPackageEntries,
		MaxFileBytes:   maxSkillPackageBytes,
		MaxTotalBytes:  maxSkillPackageBytes,
		RejectSymlinks: true,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSpec, err)
	}
	files := make([]extractedPackageFile, 0, len(entries))
	for _, entry := range entries {
		files = append(files, extractedPackageFile{rel: entry.Path, mode: entry.Mode, data: entry.Data})
	}
	return files, nil
}

func stagePackageTarBundle(
	ctx context.Context,
	opts RemoteACPOptions,
	workDir, configDir, cliBinDir, pkgName string,
	isCLI bool,
	files []extractedPackageFile,
) error {
	tarBytes, err := buildPackageTarGz(pkgName, isCLI, files)
	if err != nil {
		return err
	}
	destDir := workDir
	if isCLI {
		destDir = cliBinDir
	}
	tarPath := path.Join(configDir, ".pkg-"+pkgName+".tar.gz")
	if err := opts.Client.WriteFile(ctx, opts.Target, tarPath, "", bytes.NewReader(tarBytes)); err != nil {
		return err
	}
	_, stderr, code, err := RunSandboxCommand(ctx, opts.Client, opts.Target, "/tmp", map[string]string{
		"FUSION_DEST": destDir,
		"FUSION_TAR":  tarPath,
	}, "sh", "-c", `mkdir -p "$FUSION_DEST" && tar -xzf "$FUSION_TAR" -C "$FUSION_DEST" && rm -f "$FUSION_TAR"`)
	if err != nil || code != 0 {
		RemoveSandboxTempFile(context.WithoutCancel(ctx), opts.Client, opts.Target, tarPath)
		return fmt.Errorf("extract capability bundle %s exit=%d %s: %w", pkgName, code, strings.TrimSpace(stderr), err)
	}
	return nil
}

func writeExtractedEntry(
	ctx context.Context,
	opts RemoteACPOptions,
	workDir, cliBinDir, pkgName string,
	f extractedPackageFile,
	isCLI bool,
) error {
	if isCLI {
		dest := path.Join(cliBinDir, path.Base(f.rel))
		return opts.Client.WriteFile(ctx, opts.Target, dest, "", bytes.NewReader(f.data))
	}
	targets := []string{
		path.Join(workDir, ".agents/skills", pkgName, f.rel),
		path.Join(workDir, ".claude/skills", pkgName, f.rel),
	}
	executable := isExecutableSkillFile(f.rel, f.mode, f.data)
	for _, dest := range targets {
		if err := opts.Client.WriteFile(ctx, opts.Target, dest, "", bytes.NewReader(f.data)); err != nil {
			return err
		}
		if executable {
			_, _, _, _ = RunSandboxCommand(ctx, opts.Client, opts.Target, "/tmp", map[string]string{"FUSION_EXEC_FILE": dest}, "sh", "-c", `chmod 755 "$FUSION_EXEC_FILE"`)
		}
	}
	return nil
}

func stageMCPConfiguration(
	ctx context.Context,
	opts RemoteACPOptions,
	configDir string,
	servers []MCPServerSpec,
	envs map[string]string,
) ([]map[string]any, error) {
	if len(servers) == 0 {
		return nil, nil
	}
	if err := validateManagedMCPHeaders(servers, opts.MCPBridge, opts.StrictMCPAuthHeaders); err != nil {
		return nil, err
	}
	acpServers := make([]map[string]any, 0, len(servers))
	fileMap := make(map[string]any, len(servers))
	for _, srv := range servers {
		name := strings.TrimSpace(srv.Name)
		if name == "" {
			continue
		}
		typ := strings.TrimSpace(srv.Type)
		if typ == "" {
			typ = "http"
		}
		if typ == "stdio" {
			acpServers = append(acpServers, map[string]any{
				"name": name, "command": srv.Command, "args": srv.Args, "env": []any{},
			})
			fileMap[name] = map[string]any{"type": "stdio", "command": srv.Command, "args": srv.Args}
			continue
		}
		acpServers = append(acpServers, map[string]any{
			"name": name, "type": typ, "url": srv.URL, "headers": headerPairs(srv.Headers),
		})
		fileMap[name] = map[string]any{"type": typ, "url": srv.URL, "headers": srv.Headers}
	}
	if len(acpServers) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(map[string]any{"mcpServers": fileMap})
	if err != nil {
		return nil, err
	}
	mcpPath := path.Join(configDir, "mcp.json")
	if err := opts.Client.WriteFile(ctx, opts.Target, mcpPath, "", bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	envs["FUSION_MCP_CONFIG_FILE"] = mcpPath
	return acpServers, nil
}

func stageLarkCLIConnections(connections []agentbotv1.LarkCLIConnection, envs map[string]string) error {
	if len(connections) == 0 {
		return nil
	}
	raw, err := json.Marshal(connections)
	if err != nil {
		return err
	}
	envs["FUSION_LARK_CLI_CONNECTIONS"] = string(raw)
	if len(connections) == 1 && strings.TrimSpace(connections[0].ID) != "" {
		envs["FUSION_LARK_CLI_CONNECTION_ID"] = strings.TrimSpace(connections[0].ID)
	}
	return nil
}

func headerPairs(headers map[string]string) []map[string]string {
	if len(headers) == 0 {
		return []map[string]string{}
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]string{"name": k, "value": headers[k]})
	}
	return out
}

func validateTaskRequirement(node NodeSpec) error {
	if node.TaskRequirementDigest == "" {
		return nil
	}
	if node.Materialize == nil || len(node.CommandOverride) != 0 {
		return fmt.Errorf("%w: task requirement material unavailable", ErrInvalidSpec)
	}
	content := node.Materialize.TaskRequirement
	sum := sha256.Sum256([]byte(content))
	if content == "" || hex.EncodeToString(sum[:]) != node.TaskRequirementDigest {
		return fmt.Errorf("%w: task requirement digest mismatch", ErrInvalidSpec)
	}
	return nil
}

func stageTaskRequirement(ctx context.Context, opts RemoteACPOptions, configDir string) error {
	expected := opts.Node.TaskRequirementDigest
	if expected == "" {
		return nil
	}
	if err := validateTaskRequirement(opts.Node); err != nil {
		return err
	}
	if opts.Client == nil {
		return fmt.Errorf("%w: task requirement client unavailable", ErrInvalidSpec)
	}
	content := opts.Node.Materialize.TaskRequirement
	if !strings.HasPrefix(configDir, sandboxConfigBaseDir+"/") {
		return fmt.Errorf("%w: task requirement directory invalid", ErrInvalidSpec)
	}
	_, _, code, err := RunSandboxCommand(ctx, opts.Client, opts.Target, "/tmp", map[string]string{"FUSION_CFG_DIR": configDir}, "sh", "-c", `mkdir -p "$FUSION_CFG_DIR" && chmod 700 "$FUSION_CFG_DIR"`)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%w: create task requirement directory", ErrInvalidSpec)
	}
	file := path.Join(configDir, "task-requirement.json")
	temporary := path.Join(configDir, "task-requirement.pending")
	if err := opts.Client.WriteFile(ctx, opts.Target, temporary, "", strings.NewReader(content)); err != nil {
		return err
	}
	_, _, code, err = RunSandboxCommand(ctx, opts.Client, opts.Target, "/tmp", map[string]string{"FUSION_REQ_FILE": file, "FUSION_REQ_TEMP": temporary}, "sh", "-c", `chmod 400 "$FUSION_REQ_TEMP" && mv -f "$FUSION_REQ_TEMP" "$FUSION_REQ_FILE"`)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%w: secure task requirement file", ErrInvalidSpec)
	}
	return nil
}
