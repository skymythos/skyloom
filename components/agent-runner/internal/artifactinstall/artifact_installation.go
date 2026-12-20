package artifactinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
)

type installationLedgerEntry struct {
	artifactruntime.Installation
	Digest string `json:"digest"`
}

type artifactInstallationHandler struct {
	home, ownerID string
	mu            sync.Mutex
	activity      interface{ Begin() func() }
}

// NewArtifactInstallationHandler 绑定制品安装目录、用户和运行活动来源。
func NewArtifactInstallationHandler(home, ownerID string, activity ...interface{ Begin() func() }) http.Handler {
	handler := &artifactInstallationHandler{home: filepath.Clean(home), ownerID: strings.TrimSpace(ownerID)}
	if len(activity) > 0 {
		handler.activity = activity[0]
	}
	return handler
}

func (handler *artifactInstallationHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	generation, err := strconv.ParseUint(strings.TrimSpace(request.Header.Get("X-Fusion-Runtime-Generation")), 10, 64)
	if handler.ownerID == "" || strings.TrimSpace(request.Header.Get("X-Forwarded-User")) != handler.ownerID || err != nil || generation == 0 {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	switch {
	case request.Method == http.MethodGet && request.URL.Path == "/internal/v1/artifact-installations":
		handler.list(writer)
	case request.Method == http.MethodPost && request.URL.Path == "/internal/v1/artifact-installations/install":
		handler.install(writer, request)
	case request.Method == http.MethodGet && request.URL.Path == "/internal/v1/artifact-installations/reconcile-status":
		handler.reconcileStatus(writer)
	case request.Method == http.MethodPost && request.URL.Path == "/internal/v1/artifact-installations/reconcile":
		handler.reconcile(writer, request)
	default:
		http.NotFound(writer, request)
	}
}

func (handler *artifactInstallationHandler) reconcileStatus(writer http.ResponseWriter) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	manifest, err := agentcli.ReadSkybotManifest(handler.home)
	if err != nil {
		http.Error(writer, "reconcile_status_unavailable", http.StatusInternalServerError)
		return
	}
	writeInstallationJSON(writer, http.StatusOK, artifactruntime.ReconcileStatus{
		Revision:      manifest.Revision,
		AppliedDigest: manifest.AppliedDigest,
		Status:        manifest.Status,
		ErrorCode:     manifest.ErrorCode,
		UpdatedAt:     manifest.UpdatedAt,
	})
}

func (handler *artifactInstallationHandler) reconcile(writer http.ResponseWriter, request *http.Request) {
	raw, readErr := io.ReadAll(io.LimitReader(request.Body, artifactruntime.MaxInstallationPayloadBytes+4097))
	if readErr != nil {
		http.Error(writer, "invalid_reconcile_request", http.StatusBadRequest)
		return
	}
	input, err := artifactruntime.DecodeReconcileRequest(raw)
	if err != nil {
		http.Error(writer, "invalid_reconcile_request", http.StatusBadRequest)
		return
	}
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if handler.activity != nil {
		defer handler.activity.Begin()()
	}
	environment := map[string]string{
		"CODEX_HOME":          os.Getenv("CODEX_HOME"),
		"CLAUDE_CONFIG_DIR":   os.Getenv("CLAUDE_CONFIG_DIR"),
		"PI_CODING_AGENT_DIR": os.Getenv("PI_CODING_AGENT_DIR"),
		"DSH_HOME":            os.Getenv("DSH_HOME"),
		"QWEN_HOME":           os.Getenv("QWEN_HOME"),
	}
	manifest, err := agentcli.ReconcileSkybotCapabilities(handler.home, input, environment)
	if errors.Is(err, agentcli.ErrSkybotReconcileStaleRevision) {
		http.Error(writer, "stale_revision", http.StatusConflict)
		return
	}
	if err != nil {
		status := artifactruntime.ReconcileStatus{
			Revision:      input.Revision,
			AppliedDigest: input.DesiredDigest,
			Status:        artifactruntime.InstallationFailed,
			ErrorCode:     "skybot_reconcile_failed",
			UpdatedAt:     time.Now().UTC(),
		}
		if agentcli.IsInstallationRollbackFailure(err) {
			status.ErrorCode = "skybot_reconcile_rollback_failed"
		}
		writeInstallationJSON(writer, http.StatusOK, status)
		return
	}
	writeInstallationJSON(writer, http.StatusOK, artifactruntime.ReconcileStatus{
		Revision:      manifest.Revision,
		AppliedDigest: manifest.AppliedDigest,
		Status:        manifest.Status,
		UpdatedAt:     manifest.UpdatedAt,
	})
}

func (handler *artifactInstallationHandler) list(writer http.ResponseWriter) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	entries, err := handler.readLedger()
	if err != nil {
		http.Error(writer, "installation_ledger_unavailable", http.StatusInternalServerError)
		return
	}
	result := artifactruntime.InstallationList{Installations: make([]artifactruntime.Installation, 0, len(entries))}
	for _, entry := range entries {
		result.Installations = append(result.Installations, entry.Installation)
	}
	writeInstallationJSON(writer, http.StatusOK, result)
}

func (handler *artifactInstallationHandler) install(writer http.ResponseWriter, request *http.Request) {
	var input artifactruntime.InstallationRequest
	raw, readErr := io.ReadAll(io.LimitReader(request.Body, artifactruntime.MaxInstallationPayloadBytes+4097))
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	var extra any
	if readErr != nil || len(raw) > artifactruntime.MaxInstallationPayloadBytes+4096 || decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF || !validIdentifier(input.OperationID) {
		http.Error(writer, "invalid_installation_request", http.StatusBadRequest)
		return
	}
	encoded, err := artifactruntime.EncodeInstallationPayload(input.Payload)
	if err != nil {
		http.Error(writer, "invalid_installation_request", http.StatusBadRequest)
		return
	}
	digestBytes := sha256.Sum256(encoded)
	digest := hex.EncodeToString(digestBytes[:])
	handler.mu.Lock()
	defer handler.mu.Unlock()
	entries, err := handler.readLedger()
	if err != nil {
		http.Error(writer, "installation_ledger_unavailable", http.StatusInternalServerError)
		return
	}
	for _, entry := range entries {
		if entry.OperationID != input.OperationID {
			continue
		}
		if entry.Digest != digest {
			http.Error(writer, "operation_conflict", http.StatusConflict)
			return
		}
		if entry.Status == artifactruntime.InstallationInstalled {
			writeInstallationJSON(writer, http.StatusOK, entry.Installation)
			return
		}
	}
	bindings := make([]artifactruntime.Binding, 0, len(input.Payload.Configurations))
	for _, configuration := range input.Payload.Configurations {
		bindings = append(bindings, configuration.Binding)
	}
	result := artifactruntime.Installation{OperationID: input.OperationID, Status: artifactruntime.InstallationInstalled, Artifacts: bindings, UpdatedAt: time.Now().UTC()}
	environment := map[string]string{"CODEX_HOME": os.Getenv("CODEX_HOME"), "CLAUDE_CONFIG_DIR": os.Getenv("CLAUDE_CONFIG_DIR"), "QWEN_HOME": os.Getenv("QWEN_HOME")}
	installedEntry := installationLedgerEntry{Installation: result, Digest: digest}
	if handler.activity != nil {
		defer handler.activity.Begin()()
	}
	installErr := agentcli.InstallArtifactConfigurationWithCommit(handler.home, input.Payload, environment, func() error {
		return handler.writeLedger(upsertInstallation(entries, installedEntry))
	})
	if installErr != nil {
		result.Status = artifactruntime.InstallationFailed
		result.ErrorCode = "artifact_installation_failed"
		if agentcli.IsInstallationRollbackFailure(installErr) {
			result.ErrorCode = "artifact_installation_rollback_failed"
		}
		entries = upsertInstallation(entries, installationLedgerEntry{Installation: result, Digest: digest})
		if err := handler.writeLedger(entries); err != nil {
			http.Error(writer, "installation_ledger_unavailable", http.StatusInternalServerError)
			return
		}
	}
	writeInstallationJSON(writer, http.StatusOK, result)
}

func (handler *artifactInstallationHandler) ledgerPath() string {
	return filepath.Join(handler.home, ".fusion", "artifact-installations.json")
}
func (handler *artifactInstallationHandler) readLedger() ([]installationLedgerEntry, error) {
	raw, err := os.ReadFile(handler.ledgerPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []installationLedgerEntry
	err = json.Unmarshal(raw, &entries)
	return entries, err
}
func (handler *artifactInstallationHandler) writeLedger(entries []installationLedgerEntry) error {
	if err := os.MkdirAll(filepath.Dir(handler.ledgerPath()), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(handler.ledgerPath()), ".artifact-installations-")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(raw); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(name, handler.ledgerPath())
}
func upsertInstallation(entries []installationLedgerEntry, value installationLedgerEntry) []installationLedgerEntry {
	for index := range entries {
		if entries[index].OperationID == value.OperationID {
			entries[index] = value
			return entries
		}
	}
	return append(entries, value)
}
func writeInstallationJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func validIdentifier(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 || value == "." || value == ".." {
		return false
	}
	for _, character := range value {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || strings.ContainsRune("._:-", character) {
			continue
		}
		return false
	}
	return true
}
