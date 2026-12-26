package development

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	workspaceFileBridgePath = "/internal/v1/workspace-file-bridge"
	maxWorkspaceBridgeBytes = 16 << 20
)

type workspaceFileBridgeHandler struct {
	root          string
	ownerID       string
	generation    uint64
	activeWorkDir func(workspaceID string) string
	activity      interface{ Begin() func() }
}

func newWorkspaceFileBridgeHandler(root, ownerID string, generation uint64, activeWorkDir func(string) string, activity interface{ Begin() func() }) http.Handler {
	return &workspaceFileBridgeHandler{
		root:          filepath.Clean(root),
		ownerID:       strings.TrimSpace(ownerID),
		generation:    generation,
		activeWorkDir: activeWorkDir,
		activity:      activity,
	}
}

func (h *workspaceFileBridgeHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.activity != nil {
		defer h.activity.Begin()()
	}
	workspaceID := strings.TrimSpace(r.URL.Query().Get("workspaceId"))
	relPath, ok := cleanWorkspaceBridgeRelPath(r.URL.Query().Get("path"))
	if !ok {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.handleGet(w, r, workspaceID, relPath)
	case http.MethodPut:
		h.handlePut(w, r, workspaceID, relPath)
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *workspaceFileBridgeHandler) authorized(r *http.Request) bool {
	gen, err := strconv.ParseUint(strings.TrimSpace(r.Header.Get("X-Fusion-Runtime-Generation")), 10, 64)
	return h.ownerID != "" && strings.TrimSpace(r.Header.Get("X-Forwarded-User")) == h.ownerID && err == nil && gen == h.generation && h.generation > 0
}

func (h *workspaceFileBridgeHandler) handleGet(w http.ResponseWriter, r *http.Request, workspaceID, relPath string) {
	candidates := h.readCandidates(workspaceID, relPath)
	root, err := os.OpenRoot(h.root)
	if err != nil {
		http.Error(w, "workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	defer func() { _ = root.Close() }()
	for _, candidate := range candidates {
		data, status := readRootFileBounded(root, candidate)
		if status == http.StatusNotFound {
			continue
		}
		if status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		return
	}
	http.Error(w, "not found", http.StatusNotFound)
}

func (h *workspaceFileBridgeHandler) handlePut(w http.ResponseWriter, r *http.Request, workspaceID, relPath string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxWorkspaceBridgeBytes+1)
	data, err := io.ReadAll(io.LimitReader(r.Body, maxWorkspaceBridgeBytes+1))
	if err != nil || len(data) > maxWorkspaceBridgeBytes {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	target := h.writeTarget(workspaceID, relPath)
	root, err := os.OpenRoot(h.root)
	if err != nil {
		http.Error(w, "workspace unavailable", http.StatusServiceUnavailable)
		return
	}
	defer func() { _ = root.Close() }()
	if status := writeRootFileAtomic(root, target, data); status != http.StatusNoContent {
		http.Error(w, http.StatusText(status), status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *workspaceFileBridgeHandler) readCandidates(workspaceID, relPath string) []string {
	sub := h.activeSubDir(workspaceID)
	if sub == "" || hasTopLevelWorkspacePrefix(relPath) {
		return []string{relPath}
	}
	return []string{path.Join(sub, relPath), relPath}
}

func (h *workspaceFileBridgeHandler) writeTarget(workspaceID, relPath string) string {
	sub := h.activeSubDir(workspaceID)
	if sub == "" || hasTopLevelWorkspacePrefix(relPath) {
		return relPath
	}
	return path.Join(sub, relPath)
}

func (h *workspaceFileBridgeHandler) activeSubDir(workspaceID string) string {
	if h.activeWorkDir == nil || workspaceID == "" {
		return ""
	}
	workDir := filepath.Clean(strings.TrimSpace(h.activeWorkDir(workspaceID)))
	if workDir == "" || !filepath.IsAbs(workDir) {
		return ""
	}
	rel, err := filepath.Rel(h.root, workDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	cleaned, ok := cleanWorkspaceBridgeRelPath(filepath.ToSlash(rel))
	if !ok {
		return ""
	}
	return cleaned
}

func hasTopLevelWorkspacePrefix(relPath string) bool {
	return strings.HasPrefix(relPath, "projects/") || strings.HasPrefix(relPath, "sessions/") || strings.HasPrefix(relPath, "threads/")
}

func cleanWorkspaceBridgeRelPath(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 1024 || strings.ContainsAny(trimmed, "\x00\r\n\\") || strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "..") {
		return "", false
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+trimmed), "/")
	if cleaned == "" || cleaned == "." || isSensitiveBridgeRelPath(cleaned) {
		return "", false
	}
	return cleaned, true
}

func isSensitiveBridgeRelPath(cleaned string) bool {
	lower := strings.ToLower(cleaned)
	if isSensitiveBaseName(path.Base(lower)) {
		return true
	}
	for seg := range strings.SplitSeq(lower, "/") {
		if seg == ".fusion" || seg == ".ssh" || seg == ".git" {
			return true
		}
	}
	return false
}

func isSensitiveBaseName(base string) bool {
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	return strings.Contains(base, "id_rsa") || strings.Contains(base, "id_ed25519") || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key")
}

func ensureNoSymlinkParents(root *os.Root, relPath string, create bool) error {
	dir := path.Dir(relPath)
	if dir == "." || dir == "" {
		return nil
	}
	current := ""
	for part := range strings.SplitSeq(dir, "/") {
		current = path.Join(current, part)
		if err := ensureRootDirNoSymlink(root, current, create); err != nil {
			return err
		}
	}
	return nil
}

func ensureRootDirNoSymlink(root *os.Root, current string, create bool) error {
	info, err := root.Lstat(current)
	if errors.Is(err, fs.ErrNotExist) && create {
		if mkErr := root.Mkdir(current, 0o750); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
			return mkErr
		}
		info, err = root.Lstat(current)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return fs.ErrPermission
	}
	return nil
}

func readRootFileBounded(root *os.Root, relPath string) ([]byte, int) {
	if status := validateRootRegularFile(root, relPath); status != http.StatusOK {
		return nil, status
	}
	f, err := root.Open(relPath)
	if err != nil {
		return nil, http.StatusNotFound
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxWorkspaceBridgeBytes+1))
	if err != nil {
		return nil, http.StatusBadGateway
	}
	if len(data) > maxWorkspaceBridgeBytes {
		return nil, http.StatusRequestEntityTooLarge
	}
	return data, http.StatusOK
}

func validateRootRegularFile(root *os.Root, relPath string) int {
	if err := ensureNoSymlinkParents(root, relPath, false); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return http.StatusNotFound
		}
		return http.StatusForbidden
	}
	info, err := root.Lstat(relPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return http.StatusNotFound
		}
		return http.StatusBadGateway
	}
	if !info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0 {
		return http.StatusForbidden
	}
	if info.Size() > maxWorkspaceBridgeBytes {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusOK
}

func writeRootFileAtomic(root *os.Root, relPath string, data []byte) int {
	if err := ensureNoSymlinkParents(root, relPath, true); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return http.StatusForbidden
		}
		return http.StatusBadGateway
	}
	if info, err := root.Lstat(relPath); err == nil && (info.IsDir() || info.Mode()&fs.ModeSymlink != 0) {
		return http.StatusForbidden
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return http.StatusBadGateway
	}
	tmp := path.Join(path.Dir(relPath), ".fusion-bridge-"+hex.EncodeToString(nonce[:])+".tmp")
	if err := root.WriteFile(tmp, data, 0o600); err != nil {
		return http.StatusBadGateway
	}
	if err := root.Rename(tmp, relPath); err != nil {
		_ = root.Remove(tmp)
		return http.StatusBadGateway
	}
	return http.StatusNoContent
}
