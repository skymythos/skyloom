package integrations

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

const personalSandboxFileBridgePath = "/internal/v1/workspace-file-bridge"

type PersonalSandboxRuntime interface {
	Get(ctx context.Context, principal identity.Principal) (developmentenvironment.Environment, error)
	ConversationWorkspaceEndpoint(ctx context.Context, principal identity.Principal) (string, uint64, error)
}

type ManagedSessionLookup interface {
	GetSession(ctx context.Context, workspaceID, sessionID string) (autopilot.Session, []autopilot.SessionEvent, error)
}

type PersonalSandboxBridgeAdapter struct {
	Runtime     PersonalSandboxRuntime
	ResolveUser func(ctx context.Context, userID string) (identity.Principal, error)
	Client      *http.Client
}

func (a PersonalSandboxBridgeAdapter) ReadSandboxFile(ctx context.Context, ownerUserID, workspaceID, sandboxID, relPath string) ([]byte, error) {
	endpoint, principal, gen, err := a.resolveEndpoint(ctx, ownerUserID, workspaceID, sandboxID, relPath)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Forwarded-User", principal.SubjectID)
	req.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(gen, 10))
	a.attachDaemonBearer(ctx, req, principal, gen)
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if statusErr := mapPersonalSandboxStatus(resp.StatusCode); statusErr != nil {
		return nil, statusErr
	}
	return safeio.ReadAllLimit(resp.Body, maxLarkFileBridgeBytes)
}

func (a PersonalSandboxBridgeAdapter) WriteSandboxFile(ctx context.Context, ownerUserID, workspaceID, sandboxID, relPath string, data []byte) error {
	endpoint, principal, gen, err := a.resolveEndpoint(ctx, ownerUserID, workspaceID, sandboxID, relPath)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("X-Forwarded-User", principal.SubjectID)
	req.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(gen, 10))
	req.Header.Set("Content-Type", "application/octet-stream")
	a.attachDaemonBearer(ctx, req, principal, gen)
	resp, err := a.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return mapPersonalSandboxStatus(resp.StatusCode)
}

func (a PersonalSandboxBridgeAdapter) resolveEndpoint(ctx context.Context, ownerUserID, workspaceID, sandboxID, relPath string) (string, identity.Principal, uint64, error) {
	if a.Runtime == nil || a.ResolveUser == nil {
		return "", identity.Principal{}, 0, errFileBridgeForbidden
	}
	principal, err := a.ResolveUser(ctx, strings.TrimSpace(ownerUserID))
	if err != nil || !principal.CanAccessWorkspace(workspaceID) {
		return "", identity.Principal{}, 0, errFileBridgeForbidden
	}
	if err = a.verifyExplicitSandboxID(ctx, principal, sandboxID); err != nil {
		return "", identity.Principal{}, 0, err
	}
	base, gen, err := a.lookupRuntimeEndpoint(ctx, principal)
	if err != nil {
		return "", identity.Principal{}, 0, err
	}
	endpoint, err := buildPersonalSandboxFileURL(base, workspaceID, relPath)
	return endpoint, principal, gen, err
}

func (a PersonalSandboxBridgeAdapter) verifyExplicitSandboxID(ctx context.Context, principal identity.Principal, sandboxID string) error {
	id := strings.TrimSpace(sandboxID)
	if id == "" || id == "default" {
		return nil
	}
	env, err := a.Runtime.Get(ctx, principal)
	if err != nil {
		return mapDevelopmentRuntimeErr(err)
	}
	if env.ID != id {
		return errFileBridgeForbidden
	}
	return nil
}

func (a PersonalSandboxBridgeAdapter) lookupRuntimeEndpoint(ctx context.Context, principal identity.Principal) (string, uint64, error) {
	base, gen, err := a.Runtime.ConversationWorkspaceEndpoint(ctx, principal)
	if err != nil {
		return "", 0, mapDevelopmentRuntimeErr(err)
	}
	if gen == 0 {
		return "", 0, errFileBridgeNotFound
	}
	return base, gen, nil
}

func mapDevelopmentRuntimeErr(err error) error {
	if errors.Is(err, developmentenvironment.ErrNotFound) {
		return errFileBridgeNotFound
	}
	if errors.Is(err, developmentenvironment.ErrForbidden) {
		return errFileBridgeForbidden
	}
	return err
}

func (a PersonalSandboxBridgeAdapter) attachDaemonBearer(ctx context.Context, req *http.Request, principal identity.Principal, gen uint64) {
	tokens, ok := a.Runtime.(interface {
		DaemonBearerToken(context.Context, identity.Principal, uint64) string
	})
	if !ok {
		return
	}
	if tok := tokens.DaemonBearerToken(ctx, principal, gen); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
}

func (a PersonalSandboxBridgeAdapter) httpClient() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return safehttp.NewDirect(30 * time.Second)
}

func buildPersonalSandboxFileURL(base, workspaceID, relPath string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errFileBridgeInvalid
	}
	u.Path = personalSandboxFileBridgePath
	q := url.Values{}
	q.Set("workspaceId", workspaceID)
	q.Set("path", relPath)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func mapPersonalSandboxStatus(status int) error {
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusNotFound:
		return errFileBridgeNotFound
	case status == http.StatusForbidden:
		return errFileBridgeForbidden
	case status == http.StatusBadRequest:
		return errFileBridgeInvalid
	default:
		return errors.New("personal sandbox file bridge failed")
	}
}

type LocalConnectorBridgeAdapter struct {
	Service *localconnector.Service
}

func (a LocalConnectorBridgeAdapter) HasActiveLocalWorkspace(ctx context.Context, userID string) bool {
	if a.Service == nil {
		return false
	}
	status, err := a.Service.Status(ctx, userID)
	return err == nil && status.State == localconnector.StateOnline && status.EnvironmentTier != localconnector.TierWorkstation && len(status.DispatchedDirectories) > 0
}

func (a LocalConnectorBridgeAdapter) ReadWorkspaceFile(ctx context.Context, userID, directoryID, relPath string) ([]byte, error) {
	res, err := a.Service.ReadWorkspaceFile(ctx, userID, directoryID, relPath)
	if err != nil {
		return nil, mapLocalConnectorBridgeError(err)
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
	return mapLocalConnectorBridgeError(err)
}

func mapLocalConnectorBridgeError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, localconnector.ErrNotFound), errors.Is(err, localconnector.ErrOffline):
		return errFileBridgeNotFound
	case errors.Is(err, localconnector.ErrForbiddenDirectory), errors.Is(err, localconnector.ErrWorkstationMutuallyExcl):
		return errFileBridgeForbidden
	case errors.Is(err, localconnector.ErrInvalid):
		return errFileBridgeInvalid
	default:
		return err
	}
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
	return a.Orchestrator.ReadWorkspaceFileFromS3(ctx, runTenantScope(rec, ownerUserID), workspacesync.Layer(layer), relPath)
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
	return client.ReadFile(ctx, target, path.Join(managed.WorkspaceRootForSpec(rec.Spec), relPath), "user")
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
	remotePath := path.Join(managed.WorkspaceRootForSpec(rec.Spec), relPath)
	if parent := path.Dir(remotePath); parent != "/" && parent != "." {
		if _, _, code, mkErr := managed.RunSandboxCommand(ctx, client, target, "/tmp", map[string]string{"FUSION_DIR": parent}, "sh", "-c", `mkdir -p "$FUSION_DIR"`); mkErr != nil || code != 0 {
			if mkErr != nil {
				return mkErr
			}
			return errors.New("prepare sandbox directory failed")
		}
	}
	return client.WriteFile(ctx, target, remotePath, "user", bytes.NewReader(data))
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
	scoped := scopedManagedRun(ctx)
	if rec.WorkspaceID != workspaceID || (scoped != runID && rec.Spec.ActorUserID != "" && rec.Spec.ActorUserID != ownerUserID) {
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
