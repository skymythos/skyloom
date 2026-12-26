package integrations

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

const maxLarkFileBridgeBytes = 16 << 20

var (
	errFileBridgeNotFound  = errors.New("file not found")
	errFileBridgeForbidden = errors.New("file access forbidden")
	errFileBridgeInvalid   = errors.New("invalid file reference")
)

type LocalConnectorFileStore interface {
	ReadWorkspaceFile(ctx context.Context, userID, directoryID, relPath string) ([]byte, error)
	WriteWorkspaceFile(ctx context.Context, userID, directoryID, relPath string, data []byte) error
}

type localConnectorAvailability interface {
	HasActiveLocalWorkspace(ctx context.Context, userID string) bool
}

type ManagedRunFileStore interface {
	ReadManagedS3File(ctx context.Context, ownerUserID, workspaceID, runID, layer, relPath string) ([]byte, error)
	WriteManagedS3File(ctx context.Context, ownerUserID, workspaceID, runID, layer, relPath string, data []byte) error
	ReadManagedSandboxFile(ctx context.Context, ownerUserID, workspaceID, targetID, relPath string) ([]byte, error)
	WriteManagedSandboxFile(ctx context.Context, ownerUserID, workspaceID, targetID, relPath string, data []byte) error
}

type PersonalSandboxFileStore interface {
	ReadSandboxFile(ctx context.Context, ownerUserID, workspaceID, sandboxID, relPath string) ([]byte, error)
	WriteSandboxFile(ctx context.Context, ownerUserID, workspaceID, sandboxID, relPath string, data []byte) error
}

type LarkFileBridgeConfig struct {
	Token   string
	Local   LocalConnectorFileStore
	Managed ManagedRunFileStore
	Sandbox PersonalSandboxFileStore
	Now     func() time.Time
}

type scopedManagedRunKey struct{}

func withScopedManagedRun(ctx context.Context, runID string) context.Context {
	if strings.TrimSpace(runID) == "" {
		return ctx
	}
	return context.WithValue(ctx, scopedManagedRunKey{}, strings.TrimSpace(runID))
}

func scopedManagedRun(ctx context.Context) string {
	v, _ := ctx.Value(scopedManagedRunKey{}).(string)
	return v
}

func RegisterLarkFileBridge(mux *http.ServeMux, cfg LarkFileBridgeConfig) {
	if len(cfg.Token) < 32 {
		return
	}
	handler := LarkFileBridgeHandler(cfg)
	mux.Handle("GET "+api.LarkFileBridgePath, handler)
	mux.Handle("PUT "+api.LarkFileBridgePath, handler)
}

func LarkFileBridgeHandler(cfg LarkFileBridgeConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		now := time.Now
		if cfg.Now != nil {
			now = cfg.Now
		}
		claims, valid := VerifyFileBridgeToken(cfg.Token, token, now().UTC())
		if !valid {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handleFileBridgeRequest(w, r, cfg, claims)
	})
}

func handleFileBridgeRequest(w http.ResponseWriter, r *http.Request, cfg LarkFileBridgeConfig, claims FileBridgeClaims) {
	parsed, err := parseBridgeRef(r.URL.Query().Get("ref"), claims)
	if err != nil {
		http.Error(w, "invalid ref", http.StatusBadRequest)
		return
	}
	ctx := withScopedManagedRun(r.Context(), claims.ManagedRunID)
	if r.Method == http.MethodGet {
		data, readErr := bridgeReadFile(ctx, cfg, claims, parsed)
		if readErr != nil {
			writeFileBridgeError(w, readErr)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		return
	}
	if r.Method == http.MethodPut {
		handleFileBridgePut(w, r, ctx, cfg, claims, parsed)
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

func handleFileBridgePut(w http.ResponseWriter, r *http.Request, ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, parsed bridgeRef) {
	if claims.Shared {
		http.Error(w, "forbidden in shared mode", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLarkFileBridgeBytes)
	data, err := safeio.ReadAllLimit(r.Body, maxLarkFileBridgeBytes)
	if err != nil {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	if writeErr := bridgeWriteFile(ctx, cfg, claims, parsed, data); writeErr != nil {
		writeFileBridgeError(w, writeErr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type bridgeRef struct {
	scheme  string
	target  string
	layer   string
	relPath string
}

func parseBridgeRef(raw string, claims FileBridgeClaims) (bridgeRef, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 1024 || strings.ContainsAny(trimmed, "\x00\r\n\\") || strings.HasPrefix(trimmed, "/") {
		return bridgeRef{}, errFileBridgeInvalid
	}
	if body, ok := strings.CutPrefix(trimmed, "local://"); ok {
		return parseLocalBridgeRef(body)
	}
	if body, ok := strings.CutPrefix(trimmed, "s3://"); ok {
		return parseS3BridgeRef(body)
	}
	if body, ok := strings.CutPrefix(trimmed, "sandbox://"); ok {
		return parseSandboxBridgeRef(body)
	}
	return parseRelativeBridgeRef(trimmed, claims)
}

func parseLocalBridgeRef(body string) (bridgeRef, error) {
	dirID, rel, splitOK := splitTargetAndRel(body)
	if !splitOK {
		rel = cleanBridgeRelPath(body)
		dirID = ""
	}
	if rel == "" {
		return bridgeRef{}, errFileBridgeInvalid
	}
	return bridgeRef{scheme: "local", target: dirID, relPath: rel}, nil
}

func parseS3BridgeRef(body string) (bridgeRef, error) {
	runID, rest, ok := strings.Cut(body, "/")
	layer, rawRel, okLayer := strings.Cut(rest, "/")
	rel := cleanBridgeRelPath(rawRel)
	if !ok || !okLayer || !validBridgeSegment(runID) || !validS3BridgeLayer(layer) || rel == "" {
		return bridgeRef{}, errFileBridgeInvalid
	}
	return bridgeRef{scheme: "s3", target: runID, layer: layer, relPath: rel}, nil
}

func validS3BridgeLayer(layer string) bool {
	return layer == string(workspacesync.LayerInputs) || layer == string(workspacesync.LayerArtifacts)
}

func parseSandboxBridgeRef(body string) (bridgeRef, error) {
	target, rawRel, splitOK := strings.Cut(body, "/")
	rel := cleanBridgeRelPath(rawRel)
	if !splitOK || !validBridgeSegment(target) || rel == "" {
		return bridgeRef{}, errFileBridgeInvalid
	}
	return bridgeRef{scheme: "sandbox", target: target, relPath: rel}, nil
}

func parseRelativeBridgeRef(trimmed string, claims FileBridgeClaims) (bridgeRef, error) {
	rel := cleanBridgeRelPath(trimmed)
	if strings.Contains(trimmed, "://") || rel == "" {
		return bridgeRef{}, errFileBridgeInvalid
	}
	if claims.ManagedRunID != "" {
		return bridgeRef{scheme: "managed_auto", target: claims.ManagedRunID, relPath: rel}, nil
	}
	if envID := strings.TrimSpace(claims.EnvironmentID); envID != "" && envID != "default" {
		return bridgeRef{scheme: "sandbox", target: envID, relPath: rel}, nil
	}
	return bridgeRef{scheme: "personal_auto", relPath: rel}, nil
}

func splitTargetAndRel(body string) (string, string, bool) {
	first, rest, ok := strings.Cut(body, "/")
	if !ok || !validBridgeSegment(first) {
		return "", "", false
	}
	rel := cleanBridgeRelPath(rest)
	return first, rel, rel != ""
}

func validBridgeSegment(seg string) bool {
	return seg != "" && seg != "." && seg != ".." && !strings.ContainsAny(seg, "/\\")
}

func cleanBridgeRelPath(raw string) string {
	if strings.TrimSpace(raw) == "" || strings.HasPrefix(raw, "/") || strings.Contains(raw, "..") {
		return ""
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+raw), "/")
	if cleaned == "" || cleaned == "." || isSensitiveBridgePath(cleaned) {
		return ""
	}
	return cleaned
}

func isSensitiveBridgePath(cleaned string) bool {
	lower := strings.ToLower(cleaned)
	base := path.Base(lower)
	if base == ".env" || strings.HasPrefix(base, ".env.") || strings.Contains(base, "id_rsa") || strings.Contains(base, "id_ed25519") || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") {
		return true
	}
	return strings.HasPrefix(lower, ".ssh/") || strings.HasPrefix(lower, ".git/") || strings.Contains(lower, "/.ssh/") || strings.Contains(lower, "/.git/")
}

func bridgeReadFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, ref bridgeRef) ([]byte, error) {
	if err := checkManagedRunFence(claims, ref); err != nil {
		return nil, err
	}
	switch ref.scheme {
	case "local":
		return readLocalBridgeFile(ctx, cfg, claims, ref.target, ref.relPath)
	case "s3":
		return readS3BridgeFile(ctx, cfg, claims, ref.target, ref.layer, ref.relPath)
	case "sandbox":
		return readSandboxBridgeFile(ctx, cfg, claims, ref.target, ref.relPath)
	case "managed_auto":
		return readManagedAutoFile(ctx, cfg, claims, ref.target, ref.relPath)
	case "personal_auto":
		return readPersonalAutoFile(ctx, cfg, claims, ref.relPath)
	default:
		return nil, errFileBridgeInvalid
	}
}

func bridgeWriteFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, ref bridgeRef, data []byte) error {
	if err := checkManagedRunFence(claims, ref); err != nil {
		return err
	}
	switch ref.scheme {
	case "local":
		return writeLocalBridgeFile(ctx, cfg, claims, ref.target, ref.relPath, data)
	case "s3":
		return writeS3BridgeFile(ctx, cfg, claims, ref.target, ref.layer, ref.relPath, data)
	case "sandbox":
		return writeSandboxBridgeFile(ctx, cfg, claims, ref.target, ref.relPath, data)
	case "managed_auto":
		return writeManagedAutoFile(ctx, cfg, claims, ref.target, ref.relPath, data)
	case "personal_auto":
		return writePersonalAutoFile(ctx, cfg, claims, ref.relPath, data)
	default:
		return errFileBridgeInvalid
	}
}

func checkManagedRunFence(claims FileBridgeClaims, ref bridgeRef) error {
	if claims.ManagedRunID == "" {
		return nil
	}
	switch ref.scheme {
	case "local":
		return errFileBridgeForbidden
	case "s3", "sandbox", "managed_auto":
		if ref.target != claims.ManagedRunID {
			return errFileBridgeForbidden
		}
	}
	return nil
}

func readLocalBridgeFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, dirID, relPath string) ([]byte, error) {
	if cfg.Local == nil {
		return nil, errFileBridgeForbidden
	}
	return cfg.Local.ReadWorkspaceFile(ctx, claims.OwnerUserID, dirID, relPath)
}

func writeLocalBridgeFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, dirID, relPath string, data []byte) error {
	if cfg.Local == nil {
		return errFileBridgeForbidden
	}
	return cfg.Local.WriteWorkspaceFile(ctx, claims.OwnerUserID, dirID, relPath, data)
}

func readS3BridgeFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, runID, layer, relPath string) ([]byte, error) {
	if cfg.Managed == nil {
		return nil, errFileBridgeForbidden
	}
	return cfg.Managed.ReadManagedS3File(ctx, claims.OwnerUserID, claims.WorkspaceID, runID, layer, relPath)
}

func writeS3BridgeFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, runID, layer, relPath string, data []byte) error {
	if cfg.Managed == nil {
		return errFileBridgeForbidden
	}
	return cfg.Managed.WriteManagedS3File(ctx, claims.OwnerUserID, claims.WorkspaceID, runID, layer, relPath, data)
}

func readSandboxBridgeFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, target, relPath string) ([]byte, error) {
	if cfg.Managed != nil {
		data, err := cfg.Managed.ReadManagedSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, target, relPath)
		if !errors.Is(err, errFileBridgeNotFound) || cfg.Sandbox == nil {
			return data, err
		}
	}
	if cfg.Sandbox != nil {
		return cfg.Sandbox.ReadSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, target, relPath)
	}
	return nil, errFileBridgeForbidden
}

func writeSandboxBridgeFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, target, relPath string, data []byte) error {
	if cfg.Managed != nil {
		err := cfg.Managed.WriteManagedSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, target, relPath, data)
		if !errors.Is(err, errFileBridgeNotFound) || cfg.Sandbox == nil {
			return err
		}
	}
	if cfg.Sandbox != nil {
		return cfg.Sandbox.WriteSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, target, relPath, data)
	}
	return errFileBridgeForbidden
}

func readManagedAutoFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, runID, relPath string) ([]byte, error) {
	if cfg.Managed == nil {
		return nil, errFileBridgeForbidden
	}
	data, err := cfg.Managed.ReadManagedSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, runID, relPath)
	if !errors.Is(err, errFileBridgeNotFound) {
		return data, err
	}
	for _, layer := range candidateS3LayersForRead(relPath) {
		data, s3Err := cfg.Managed.ReadManagedS3File(ctx, claims.OwnerUserID, claims.WorkspaceID, runID, string(layer), relPath)
		if s3Err == nil || !errors.Is(s3Err, errFileBridgeNotFound) {
			return data, s3Err
		}
	}
	return nil, errFileBridgeNotFound
}

func writeManagedAutoFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, runID, relPath string, data []byte) error {
	if cfg.Managed == nil {
		return errFileBridgeForbidden
	}
	err := cfg.Managed.WriteManagedSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, runID, relPath, data)
	if !errors.Is(err, errFileBridgeNotFound) {
		return err
	}
	layer := workspacesync.LayerArtifacts
	if strings.HasPrefix(relPath, "inputs/") {
		layer = workspacesync.LayerInputs
	}
	return cfg.Managed.WriteManagedS3File(ctx, claims.OwnerUserID, claims.WorkspaceID, runID, string(layer), relPath, data)
}

func candidateS3LayersForRead(relPath string) []workspacesync.Layer {
	if strings.HasPrefix(relPath, "inputs/") {
		return []workspacesync.Layer{workspacesync.LayerInputs}
	}
	return []workspacesync.Layer{workspacesync.LayerArtifacts, workspacesync.LayerInputs}
}

func preferLocalConnector(ctx context.Context, cfg LarkFileBridgeConfig, userID string) bool {
	if cfg.Local == nil {
		return false
	}
	if probe, ok := cfg.Local.(localConnectorAvailability); ok {
		return probe.HasActiveLocalWorkspace(ctx, userID)
	}
	return cfg.Sandbox == nil
}

func readPersonalAutoFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, relPath string) ([]byte, error) {
	if preferLocalConnector(ctx, cfg, claims.OwnerUserID) {
		return cfg.Local.ReadWorkspaceFile(ctx, claims.OwnerUserID, "", relPath)
	}
	if cfg.Sandbox != nil {
		return cfg.Sandbox.ReadSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, "", relPath)
	}
	if cfg.Local != nil {
		return cfg.Local.ReadWorkspaceFile(ctx, claims.OwnerUserID, "", relPath)
	}
	return nil, errFileBridgeForbidden
}

func writePersonalAutoFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, relPath string, data []byte) error {
	if preferLocalConnector(ctx, cfg, claims.OwnerUserID) {
		return cfg.Local.WriteWorkspaceFile(ctx, claims.OwnerUserID, "", relPath, data)
	}
	if cfg.Sandbox != nil {
		return cfg.Sandbox.WriteSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, "", relPath, data)
	}
	if cfg.Local != nil {
		return cfg.Local.WriteWorkspaceFile(ctx, claims.OwnerUserID, "", relPath, data)
	}
	return errFileBridgeForbidden
}

func writeFileBridgeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errFileBridgeForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, errFileBridgeNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, errFileBridgeInvalid):
		http.Error(w, "invalid request", http.StatusBadRequest)
	default:
		http.Error(w, "file bridge error", http.StatusBadGateway)
	}
}
