package integrations

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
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
	parsed, err := parseBridgeRef(r.URL.Query().Get("ref"), claims.EnvironmentID)
	if err != nil {
		http.Error(w, "invalid ref", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodGet {
		data, readErr := bridgeReadFile(r.Context(), cfg, claims, parsed)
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
		if writeErr := bridgeWriteFile(r.Context(), cfg, claims, parsed, data); writeErr != nil {
			writeFileBridgeError(w, writeErr)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

type bridgeRef struct {
	scheme  string
	target  string
	layer   string
	relPath string
}

func parseBridgeRef(raw, defaultEnvID string) (bridgeRef, error) {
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
	return parseDefaultBridgeRef(trimmed, defaultEnvID)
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

func parseDefaultBridgeRef(trimmed, defaultEnvID string) (bridgeRef, error) {
	rel := cleanBridgeRelPath(trimmed)
	if strings.Contains(trimmed, "://") || rel == "" {
		return bridgeRef{}, errFileBridgeInvalid
	}
	if defaultEnvID != "" {
		return bridgeRef{scheme: "sandbox", target: defaultEnvID, relPath: rel}, nil
	}
	return bridgeRef{scheme: "local", relPath: rel}, nil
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
	switch ref.scheme {
	case "local":
		if cfg.Local == nil {
			return nil, errFileBridgeForbidden
		}
		return cfg.Local.ReadWorkspaceFile(ctx, claims.OwnerUserID, ref.target, ref.relPath)
	case "s3":
		if cfg.Managed == nil {
			return nil, errFileBridgeForbidden
		}
		return cfg.Managed.ReadManagedS3File(ctx, claims.OwnerUserID, claims.WorkspaceID, ref.target, ref.layer, ref.relPath)
	case "sandbox":
		if cfg.Managed != nil {
			data, err := cfg.Managed.ReadManagedSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, ref.target, ref.relPath)
			if !errors.Is(err, errFileBridgeNotFound) || cfg.Sandbox == nil {
				return data, err
			}
		}
		if cfg.Sandbox != nil {
			return cfg.Sandbox.ReadSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, ref.target, ref.relPath)
		}
		return nil, errFileBridgeForbidden
	default:
		return nil, errFileBridgeInvalid
	}
}

func bridgeWriteFile(ctx context.Context, cfg LarkFileBridgeConfig, claims FileBridgeClaims, ref bridgeRef, data []byte) error {
	switch ref.scheme {
	case "local":
		if cfg.Local == nil {
			return errFileBridgeForbidden
		}
		return cfg.Local.WriteWorkspaceFile(ctx, claims.OwnerUserID, ref.target, ref.relPath, data)
	case "s3":
		if cfg.Managed == nil {
			return errFileBridgeForbidden
		}
		return cfg.Managed.WriteManagedS3File(ctx, claims.OwnerUserID, claims.WorkspaceID, ref.target, ref.layer, ref.relPath, data)
	case "sandbox":
		if cfg.Managed != nil {
			err := cfg.Managed.WriteManagedSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, ref.target, ref.relPath, data)
			if !errors.Is(err, errFileBridgeNotFound) || cfg.Sandbox == nil {
				return err
			}
		}
		if cfg.Sandbox != nil {
			return cfg.Sandbox.WriteSandboxFile(ctx, claims.OwnerUserID, claims.WorkspaceID, ref.target, ref.relPath, data)
		}
		return errFileBridgeForbidden
	default:
		return errFileBridgeInvalid
	}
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

type LocalConnectorBridgeAdapter struct {
	Service *localconnector.Service
}

func (a LocalConnectorBridgeAdapter) ReadWorkspaceFile(ctx context.Context, userID, directoryID, relPath string) ([]byte, error) {
	res, err := a.Service.ReadWorkspaceFile(ctx, userID, directoryID, relPath)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.ContentBase64)
}

func (a LocalConnectorBridgeAdapter) WriteWorkspaceFile(ctx context.Context, userID, directoryID, relPath string, data []byte) error {
	_, err := a.Service.MutateWorkspaceFile(ctx, userID, localconnector.WorkspaceFileMutateRequest{
		DirectoryID:   directoryID,
		Action:        "write",
		Path:          relPath,
		ContentBase64: base64.StdEncoding.EncodeToString(data),
		Overwrite:     true,
	})
	return err
}

type ManagedFileBridgeAdapter struct {
	Orchestrator *managed.Orchestrator
	Pool         *e2bpool.Pool
	Blobs        transcriptstore.BlobSink
}

func (a ManagedFileBridgeAdapter) ReadManagedS3File(ctx context.Context, ownerUserID, workspaceID, runID, layer, relPath string) ([]byte, error) {
	rec, err := a.authorizedRun(ctx, ownerUserID, workspaceID, runID)
	if err != nil {
		return nil, err
	}
	if a.Orchestrator == nil {
		return nil, errFileBridgeForbidden
	}
	scope := runTenantScope(rec, ownerUserID)
	return a.Orchestrator.ReadWorkspaceFileFromS3(ctx, scope, workspacesync.Layer(layer), relPath)
}

func (a ManagedFileBridgeAdapter) WriteManagedS3File(ctx context.Context, ownerUserID, workspaceID, runID, layer, relPath string, data []byte) error {
	rec, err := a.authorizedRun(ctx, ownerUserID, workspaceID, runID)
	if err != nil {
		return err
	}
	if a.Blobs == nil {
		return errFileBridgeForbidden
	}
	key, err := runTenantScope(rec, ownerUserID).ObjectKey(workspacesync.Layer(layer), relPath)
	if err != nil {
		return errFileBridgeInvalid
	}
	return a.Blobs.PutSegment(ctx, key, data)
}

func (a ManagedFileBridgeAdapter) ReadManagedSandboxFile(ctx context.Context, ownerUserID, workspaceID, targetID, relPath string) ([]byte, error) {
	rec, err := a.authorizedRun(ctx, ownerUserID, workspaceID, targetID)
	if err != nil {
		return nil, err
	}
	if a.Pool == nil || rec.SandboxID == "" {
		return nil, errFileBridgeNotFound
	}
	client, _, err := a.Pool.Client(rec.ClusterID)
	if err != nil {
		return nil, err
	}
	target := a.Pool.ResolveEnvdTarget(ctx, rec.ClusterID, rec.SandboxID)
	return client.ReadFile(ctx, target, path.Join("/workspace", relPath), "user")
}

func (a ManagedFileBridgeAdapter) WriteManagedSandboxFile(ctx context.Context, ownerUserID, workspaceID, targetID, relPath string, data []byte) error {
	rec, err := a.authorizedRun(ctx, ownerUserID, workspaceID, targetID)
	if err != nil {
		return err
	}
	if a.Pool == nil || rec.SandboxID == "" {
		return errFileBridgeNotFound
	}
	client, _, err := a.Pool.Client(rec.ClusterID)
	if err != nil {
		return err
	}
	target := a.Pool.ResolveEnvdTarget(ctx, rec.ClusterID, rec.SandboxID)
	return client.WriteFile(ctx, target, path.Join("/workspace", relPath), "user", bytes.NewReader(data))
}

func (a ManagedFileBridgeAdapter) authorizedRun(ctx context.Context, ownerUserID, workspaceID, runID string) (managed.RunRecord, error) {
	if a.Orchestrator == nil {
		return managed.RunRecord{}, errFileBridgeNotFound
	}
	rec, err := a.Orchestrator.GetRun(ctx, workspaceID, runID)
	if errors.Is(err, managed.ErrRunNotFound) {
		return managed.RunRecord{}, errFileBridgeNotFound
	}
	if err != nil {
		return managed.RunRecord{}, err
	}
	if rec.WorkspaceID != workspaceID || (rec.Spec.ActorUserID != "" && rec.Spec.ActorUserID != ownerUserID) {
		return managed.RunRecord{}, errFileBridgeForbidden
	}
	return rec, nil
}

func runTenantScope(rec managed.RunRecord, ownerUserID string) workspacesync.TenantScope {
	if rec.Spec.WorkspaceScope != nil && rec.Spec.WorkspaceScope.Validate() == nil {
		return *rec.Spec.WorkspaceScope
	}
	user := rec.Spec.ActorUserID
	if user == "" {
		user = ownerUserID
	}
	return workspacesync.TenantScope{OrgID: "default", WorkspaceID: rec.WorkspaceID, UserID: user}
}
