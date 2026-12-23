package localconnector

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// DeviceCapabilities 描述在线设备上报的本机浏览器协同、桌面版 VS Code 与 Web IDE 能力。
type DeviceCapabilities struct {
	BrowserMode            string `json:"browserMode"`
	DesktopVSCodeAvailable bool   `json:"desktopVSCodeAvailable"`
	VSCodeWebAvailable     bool   `json:"vscodeWebAvailable"`
	VSCodeWebSource        string `json:"vscodeWebSource"`
}

// WorkspaceFileEntry 描述授权本机目录内的文件/目录元数据。
type WorkspaceFileEntry struct {
	Path      string     `json:"path"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Size      int64      `json:"size"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// WorkspaceFilesResult 为 ListWorkspaceFiles 响应数据。
type WorkspaceFilesResult struct {
	DirectoryID string               `json:"directoryId"`
	Path        string               `json:"path"`
	Files       []WorkspaceFileEntry `json:"files"`
	Truncated   bool                 `json:"truncated"`
}

// WorkspaceFileReadResult 为 ReadWorkspaceFile 响应数据。
type WorkspaceFileReadResult struct {
	DirectoryID   string     `json:"directoryId"`
	Path          string     `json:"path"`
	Size          int64      `json:"size"`
	UpdatedAt     *time.Time `json:"updatedAt,omitempty"`
	Binary        bool       `json:"binary"`
	Editable      bool       `json:"editable"`
	ContentBase64 string     `json:"contentBase64"`
}

// WorkspaceFileMutateRequest 描述工作区文件增删改请求。
type WorkspaceFileMutateRequest struct {
	DirectoryID   string `json:"directoryId,omitempty"`
	Action        string `json:"action"`
	Path          string `json:"path"`
	TargetPath    string `json:"targetPath,omitempty"`
	ContentBase64 string `json:"contentBase64,omitempty"`
	Overwrite     bool   `json:"overwrite,omitempty"`
}

// WorkspaceFileMutateResult 描述工作区文件变更结果。
type WorkspaceFileMutateResult struct {
	OK        bool       `json:"ok"`
	Path      string     `json:"path"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

// GitChangeFile 描述单个未提交的 Git 变更条目。
type GitChangeFile struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
}

// GitChangesResult 描述工作区 Git 变更汇总。
type GitChangesResult struct {
	IsGitRepository bool            `json:"isGitRepository"`
	Branch          string          `json:"branch"`
	Head            string          `json:"head"`
	Files           []GitChangeFile `json:"files"`
	Truncated       bool            `json:"truncated"`
}

// GitFileDiffResult 描述单文件 HEAD 与工作区差异。
type GitFileDiffResult struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"`
	Binary    bool   `json:"binary"`
	Original  string `json:"original"`
	Modified  string `json:"modified"`
	Truncated bool   `json:"truncated"`
}

// OpenIDEResult 描述打开本机桌面版 VS Code 或后台 Web IDE 后的结果。
type OpenIDEResult struct {
	Supported    bool   `json:"supported"`
	Source       string `json:"source"`
	OpenedTarget string `json:"openedTarget,omitempty"`
	URL          string `json:"url,omitempty"`
}

// OpenBrowserResult 描述在本机默认浏览器打开链接后的结果。
type OpenBrowserResult struct {
	Opened bool `json:"opened"`
}

// ConfigureBrowserResult 描述切换本机 Chrome 协同模式后的结果。
type ConfigureBrowserResult struct {
	Mode string `json:"mode"`
}

func (s *Service) resolveAuthorizedDirectory(ctx context.Context, userID, directoryID string) (DispatchedDirectory, error) {
	if strings.TrimSpace(userID) == "" {
		return DispatchedDirectory{}, ErrInvalid
	}
	status, err := s.Status(ctx, userID)
	if err != nil {
		return DispatchedDirectory{}, err
	}
	if status.EnvironmentTier == TierWorkstation {
		return DispatchedDirectory{}, ErrWorkstationMutuallyExcl
	}
	if status.State != StateOnline {
		return DispatchedDirectory{}, ErrOffline
	}
	if len(status.DispatchedDirectories) == 0 {
		return DispatchedDirectory{}, ErrNotFound
	}
	target := strings.TrimSpace(directoryID)
	if target == "" {
		return status.DispatchedDirectories[0], nil
	}
	for _, dir := range status.DispatchedDirectories {
		if dir.ID == target || dir.Path == target {
			return dir, nil
		}
	}
	return DispatchedDirectory{}, ErrForbiddenDirectory
}

func (s *Service) ListWorkspaceFiles(ctx context.Context, userID, directoryID string) (WorkspaceFilesResult, error) {
	dir, err := s.resolveAuthorizedDirectory(ctx, userID, directoryID)
	if err != nil {
		return WorkspaceFilesResult{}, err
	}
	raw, err := s.hub.CallDevice(ctx, userID, "fs.tree", map[string]any{"workspaceId": dir.ID})
	if err != nil {
		return WorkspaceFilesResult{}, err
	}
	var res struct {
		Files     []WorkspaceFileEntry `json:"files"`
		Truncated bool                 `json:"truncated"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return WorkspaceFilesResult{}, err
	}
	if res.Files == nil {
		res.Files = []WorkspaceFileEntry{}
	}
	return WorkspaceFilesResult{
		DirectoryID: dir.ID,
		Path:        dir.Path,
		Files:       res.Files,
		Truncated:   res.Truncated,
	}, nil
}

func (s *Service) ReadWorkspaceFile(ctx context.Context, userID, directoryID, relPath string) (WorkspaceFileReadResult, error) {
	if strings.TrimSpace(relPath) == "" {
		return WorkspaceFileReadResult{}, ErrInvalid
	}
	dir, err := s.resolveAuthorizedDirectory(ctx, userID, directoryID)
	if err != nil {
		return WorkspaceFileReadResult{}, err
	}
	raw, err := s.hub.CallDevice(ctx, userID, "fs.statRead", map[string]string{"workspaceId": dir.ID, "path": relPath})
	if err != nil {
		return WorkspaceFileReadResult{}, err
	}
	var out WorkspaceFileReadResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return WorkspaceFileReadResult{}, err
	}
	out.DirectoryID = dir.ID
	return out, nil
}

func (s *Service) MutateWorkspaceFile(ctx context.Context, userID string, req WorkspaceFileMutateRequest) (WorkspaceFileMutateResult, error) {
	if strings.TrimSpace(req.Path) == "" || !validMutateAction(req.Action) {
		return WorkspaceFileMutateResult{}, ErrInvalid
	}
	dir, err := s.resolveAuthorizedDirectory(ctx, userID, req.DirectoryID)
	if err != nil {
		return WorkspaceFileMutateResult{}, err
	}
	raw, err := s.hub.CallDevice(ctx, userID, "fs.mutate", map[string]any{
		"workspaceId":   dir.ID,
		"action":        req.Action,
		"path":          req.Path,
		"targetPath":    req.TargetPath,
		"contentBase64": req.ContentBase64,
		"overwrite":     req.Overwrite,
	})
	if err != nil {
		return WorkspaceFileMutateResult{}, err
	}
	var out WorkspaceFileMutateResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return WorkspaceFileMutateResult{}, err
	}
	return out, nil
}

func validMutateAction(action string) bool {
	switch action {
	case "write", "create", "mkdir", "rename", "delete":
		return true
	default:
		return false
	}
}

func (s *Service) WorkspaceGitChanges(ctx context.Context, userID, directoryID string) (GitChangesResult, error) {
	dir, err := s.resolveAuthorizedDirectory(ctx, userID, directoryID)
	if err != nil {
		return GitChangesResult{}, err
	}
	raw, err := s.hub.CallDevice(ctx, userID, "git.changes", map[string]string{"workspaceId": dir.ID})
	if err != nil {
		return GitChangesResult{}, err
	}
	var out GitChangesResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return GitChangesResult{}, err
	}
	if out.Files == nil {
		out.Files = []GitChangeFile{}
	}
	return out, nil
}

func (s *Service) WorkspaceGitDiff(ctx context.Context, userID, directoryID, relPath string) (GitFileDiffResult, error) {
	if strings.TrimSpace(relPath) == "" {
		return GitFileDiffResult{}, ErrInvalid
	}
	dir, err := s.resolveAuthorizedDirectory(ctx, userID, directoryID)
	if err != nil {
		return GitFileDiffResult{}, err
	}
	raw, err := s.hub.CallDevice(ctx, userID, "git.fileDiff", map[string]string{"workspaceId": dir.ID, "path": relPath})
	if err != nil {
		return GitFileDiffResult{}, err
	}
	var out GitFileDiffResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return GitFileDiffResult{}, err
	}
	return out, nil
}

func (s *Service) OpenWorkspaceIDE(ctx context.Context, userID, directoryID, target string, installIfMissing bool) (OpenIDEResult, error) {
	normalizedTarget := strings.TrimSpace(target)
	if normalizedTarget == "" {
		normalizedTarget = "auto"
	}
	switch normalizedTarget {
	case "auto", "desktop", "web":
	default:
		return OpenIDEResult{}, ErrInvalid
	}
	dir, err := s.resolveAuthorizedDirectory(ctx, userID, directoryID)
	if err != nil {
		return OpenIDEResult{}, err
	}
	raw, err := s.hub.CallDevice(ctx, userID, "ide.openVSCodeWeb", map[string]any{
		"workspaceId":      dir.ID,
		"installIfMissing": installIfMissing,
		"target":           normalizedTarget,
	})
	if err != nil {
		return OpenIDEResult{}, err
	}
	var out OpenIDEResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return OpenIDEResult{}, err
	}
	if out.Source == "" {
		out.Source = "none"
	}
	return out, nil
}

func (s *Service) OpenBrowserURL(ctx context.Context, userID, rawURL string) (OpenBrowserResult, error) {
	if strings.TrimSpace(userID) == "" || !validExternalBrowserURL(rawURL) {
		return OpenBrowserResult{}, ErrInvalid
	}
	if s.currentTier(ctx, userID) == TierWorkstation {
		return OpenBrowserResult{}, ErrWorkstationMutuallyExcl
	}
	raw, err := s.hub.CallDevice(ctx, userID, "browser.openURL", map[string]string{"url": strings.TrimSpace(rawURL)})
	if err != nil {
		return OpenBrowserResult{}, err
	}
	var out OpenBrowserResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return OpenBrowserResult{}, err
	}
	return out, nil
}

func (s *Service) ConfigureBrowser(ctx context.Context, userID, mode string) (ConfigureBrowserResult, error) {
	trimmed := strings.TrimSpace(mode)
	if strings.TrimSpace(userID) == "" || (trimmed != "isolated" && trimmed != "attach") {
		return ConfigureBrowserResult{}, ErrInvalid
	}
	if s.currentTier(ctx, userID) == TierWorkstation {
		return ConfigureBrowserResult{}, ErrWorkstationMutuallyExcl
	}
	raw, err := s.hub.CallDevice(ctx, userID, "browser.configure", map[string]string{"mode": trimmed})
	if err != nil {
		return ConfigureBrowserResult{}, err
	}
	var out ConfigureBrowserResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return ConfigureBrowserResult{}, err
	}
	return out, nil
}

func validExternalBrowserURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
		return false
	}
	parsed, err := url.Parse(trimmed)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}
