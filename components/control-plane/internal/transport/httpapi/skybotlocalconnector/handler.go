package skybotlocalconnector

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	lc "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type Service interface {
	Status(ctx context.Context, userID string) (lc.Status, error)
	CreatePairing(ctx context.Context, userID string) (lc.PairingCode, error)
	ExchangeDevice(ctx context.Context, code string, meta lc.DeviceMeta) (lc.ExchangeResult, error)
	Unpair(ctx context.Context, userID string) error
	SaveWorkspaces(ctx context.Context, userID string, expectedRevision uint64, dirs []lc.DispatchedDirectory) (lc.Status, error)
	PickDirectory(ctx context.Context, userID, prompt string) (lc.PickedDirectory, error)
	BrowseDirectories(ctx context.Context, userID, path string) (lc.BrowseDirectoriesResult, error)
	RelayToolRPC(ctx context.Context, userID, method string, params json.RawMessage) (json.RawMessage, error)
	StageDeviceImport(ctx context.Context, authHeader, deviceName string, manifest json.RawMessage) (lc.ImportStagingReceipt, error)
	GetImportStaging(ctx context.Context, userID string) (lc.ImportStagingStatus, error)
	ClearImportStaging(ctx context.Context, userID string) error
	ListWorkspaceFiles(ctx context.Context, userID, directoryID string) (lc.WorkspaceFilesResult, error)
	ReadWorkspaceFile(ctx context.Context, userID, directoryID, relPath string) (lc.WorkspaceFileReadResult, error)
	MutateWorkspaceFile(ctx context.Context, userID string, req lc.WorkspaceFileMutateRequest) (lc.WorkspaceFileMutateResult, error)
	WorkspaceGitChanges(ctx context.Context, userID, directoryID string) (lc.GitChangesResult, error)
	WorkspaceGitDiff(ctx context.Context, userID, directoryID, relPath string) (lc.GitFileDiffResult, error)
	ListWorkspaceJobs(ctx context.Context, userID string, filter lc.JobListFilter) (lc.WorkspaceJobsResult, error)
	OpenWorkspaceIDE(ctx context.Context, userID, directoryID, target string, installIfMissing bool) (lc.OpenIDEResult, error)
	OpenBrowserURL(ctx context.Context, userID, rawURL string) (lc.OpenBrowserResult, error)
	ConfigureBrowser(ctx context.Context, userID, mode string) (lc.ConfigureBrowserResult, error)
}

type TunnelHandler interface {
	ServeTunnel(w http.ResponseWriter, r *http.Request)
}

type Handler struct {
	service       Service
	tunnel        TunnelHandler
	internalToken string
}

func New(service Service, tunnel TunnelHandler, internalToken string) Handler {
	return Handler{
		service:       service,
		tunnel:        tunnel,
		internalToken: strings.TrimSpace(internalToken),
	}
}

func (h Handler) Status(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	status, err := h.service.Status(r.Context(), owner.SubjectID)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, status)
}

func (h Handler) Pair(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok || !readJSON(w, r, &struct{}{}) {
		return
	}
	pairing, err := h.service.CreatePairing(r.Context(), owner.SubjectID)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.Created(w, r, pairing)
}

func (h Handler) Unpair(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok || !readJSON(w, r, &struct{}{}) {
		return
	}
	if err := h.service.Unpair(r.Context(), owner.SubjectID); err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"unpaired": true})
}

func (h Handler) PickDirectory(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		Prompt string `json:"prompt"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	picked, err := h.service.PickDirectory(r.Context(), owner.SubjectID, input.Prompt)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, picked)
}

func (h Handler) BrowseDirectories(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	res, err := h.service.BrowseDirectories(r.Context(), owner.SubjectID, r.URL.Query().Get("path"))
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) SaveWorkspaces(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		ExpectedRevision uint64                   `json:"expectedRevision"`
		Directories      []lc.DispatchedDirectory `json:"directories"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	status, err := h.service.SaveWorkspaces(r.Context(), owner.SubjectID, input.ExpectedRevision, input.Directories)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, status)
}

func (h Handler) DeviceExchange(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Code       string `json:"code"`
		DeviceID   string `json:"deviceId"`
		DeviceName string `json:"deviceName"`
		OS         string `json:"os"`
		Arch       string `json:"arch"`
		Version    string `json:"version"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	res, err := h.service.ExchangeDevice(r.Context(), input.Code, lc.DeviceMeta{
		DeviceID:   input.DeviceID,
		DeviceName: input.DeviceName,
		OS:         input.OS,
		Arch:       input.Arch,
		Version:    input.Version,
	})
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.Created(w, r, res)
}

func (h Handler) ServeTunnel(w http.ResponseWriter, r *http.Request) {
	if h.tunnel == nil {
		writeFailure(w, r, lc.ErrUnavailable)
		return
	}
	h.tunnel.ServeTunnel(w, r)
}

func (h Handler) InternalRelayRPC(w http.ResponseWriter, r *http.Request) {
	if !h.authorizedInternal(r) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "skybot.local_connector.unauthorized"})
		return
	}
	var input struct {
		UserID string          `json:"userId"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	res, err := h.service.RelayToolRPC(r.Context(), input.UserID, input.Method, input.Params)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]json.RawMessage{"result": res})
}

func (h Handler) ListWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	res, err := h.service.ListWorkspaceFiles(r.Context(), owner.SubjectID, r.URL.Query().Get("directoryId"))
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) ReadWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	res, err := h.service.ReadWorkspaceFile(r.Context(), owner.SubjectID, r.URL.Query().Get("directoryId"), r.URL.Query().Get("path"))
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) MutateWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	var input lc.WorkspaceFileMutateRequest
	if err := decode.JSONBody(r, &input, 4<<20); err != nil {
		writeFailure(w, r, lc.ErrInvalid)
		return
	}
	res, err := h.service.MutateWorkspaceFile(r.Context(), owner.SubjectID, input)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) WorkspaceGitChanges(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	res, err := h.service.WorkspaceGitChanges(r.Context(), owner.SubjectID, r.URL.Query().Get("directoryId"))
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) WorkspaceGitDiff(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	res, err := h.service.WorkspaceGitDiff(r.Context(), owner.SubjectID, r.URL.Query().Get("directoryId"), r.URL.Query().Get("path"))
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) ListWorkspaceJobs(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	limit := 0
	if rawLimit := strings.TrimSpace(query.Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 100 {
			writeFailure(w, r, lc.ErrInvalid)
			return
		}
		limit = parsed
	}
	res, err := h.service.ListWorkspaceJobs(r.Context(), owner.SubjectID, lc.JobListFilter{
		DirectoryID:    query.Get("directoryId"),
		ConversationID: query.Get("conversationId"),
		TurnID:         query.Get("turnId"),
		Limit:          limit,
	})
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) OpenWorkspaceIDE(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		DirectoryID      string `json:"directoryId"`
		InstallIfMissing bool   `json:"installIfMissing"`
		Target           string `json:"target"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	res, err := h.service.OpenWorkspaceIDE(r.Context(), owner.SubjectID, input.DirectoryID, input.Target, input.InstallIfMissing)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) OpenBrowserURL(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	res, err := h.service.OpenBrowserURL(r.Context(), owner.SubjectID, input.URL)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) ConfigureBrowser(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		Mode string `json:"mode"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	res, err := h.service.ConfigureBrowser(r.Context(), owner.SubjectID, input.Mode)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, res)
}

func (h Handler) authorizedInternal(r *http.Request) bool {
	if h.internalToken == "" {
		return false
	}
	token, ok := strings.CutPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(h.internalToken)) == 1
}

func humanOwner(w http.ResponseWriter, r *http.Request) (iam.Principal, bool) {
	w.Header().Set("Cache-Control", "no-store")
	principal, err := authz.Principal(r.Context())
	if err != nil || principal.IsService() {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "skybot.local_connector.unauthorized"})
		return iam.Principal{}, false
	}
	return principal, true
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if err := decode.JSONBody(r, target, 256<<10); err != nil {
		writeFailure(w, r, lc.ErrInvalid)
		return false
	}
	return true
}

func writeFailure(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusInternalServerError, "failed"
	switch {
	case errors.Is(err, lc.ErrUnauthorized):
		status, code = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, lc.ErrWorkstationMutuallyExcl), errors.Is(err, lc.ErrRevisionConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, lc.ErrForbiddenDirectory), errors.Is(err, lc.ErrInvalid), errors.Is(err, lc.ErrPairingInvalid):
		status, code = http.StatusBadRequest, "invalid"
	case errors.Is(err, lc.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, lc.ErrOffline), errors.Is(err, lc.ErrUnavailable):
		status, code = http.StatusServiceUnavailable, "offline"
	case errors.Is(err, lc.ErrHeadlessEnvironment):
		status, code = http.StatusPreconditionFailed, "headless"
	}
	response.Failure(w, r, response.Fault{Status: status, Code: "skybot.local_connector." + code})
}
