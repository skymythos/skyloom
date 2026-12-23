package skybotlocalconnector

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	lc "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/generated"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const maxImportStagingBodyBytes = 34 << 20

func (h Handler) StageDeviceImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input generated.LocalConnectorStageDeviceImportRequest
	if err := decode.JSONBody(r, &input, maxImportStagingBodyBytes); err != nil {
		writeDecodeFailure(w, r, err)
		return
	}
	if !validImportManifest(input.Manifest) {
		writeFailure(w, r, lc.ErrInvalid)
		return
	}
	manifestRaw, err := json.Marshal(input.Manifest)
	if err != nil {
		writeFailure(w, r, lc.ErrInvalid)
		return
	}
	deviceName := ""
	if input.DeviceName != nil {
		deviceName = *input.DeviceName
	}
	receipt, err := h.service.StageDeviceImport(r.Context(), r.Header.Get("Authorization"), deviceName, manifestRaw)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.Created(w, r, receipt)
}

func (h Handler) GetImportStaging(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok {
		return
	}
	staging, err := h.service.GetImportStaging(r.Context(), owner.SubjectID)
	if err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, staging)
}

func (h Handler) ClearImportStaging(w http.ResponseWriter, r *http.Request) {
	owner, ok := humanOwner(w, r)
	if !ok || !readJSON(w, r, &struct{}{}) {
		return
	}
	if err := h.service.ClearImportStaging(r.Context(), owner.SubjectID); err != nil {
		writeFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"cleared": true})
}

func writeDecodeFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, decode.ErrBodyTooLarge) {
		response.Failure(w, r, response.Fault{Status: http.StatusRequestEntityTooLarge, Code: "skybot.local_connector.payload_too_large"})
		return
	}
	if errors.Is(err, decode.ErrUnsupportedContentType) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnsupportedMediaType, Code: "skybot.local_connector.unsupported_content_type"})
		return
	}
	writeFailure(w, r, lc.ErrInvalid)
}

func validImportManifest(m generated.LocalConnectorImportManifest) bool {
	if m.SchemaVersion != 1 || m.Items == nil {
		return false
	}
	for _, item := range m.Items {
		if !validImportItem(item) {
			return false
		}
	}
	return true
}

func validImportItem(item generated.LocalConnectorImportItem) bool {
	if strings.TrimSpace(item.Id) == "" || strings.TrimSpace(item.Name) == "" {
		return false
	}
	switch item.Kind {
	case "instructions", "skill", "mcp":
	case "session":
		if !validImportSession(item.Session) {
			return false
		}
	default:
		return false
	}
	switch item.Source {
	case "codex", "claude":
	default:
		return false
	}
	if item.Scope != nil && *item.Scope != "global" && *item.Scope != "project" {
		return false
	}
	return item.Mcp == nil || validImportMCP(*item.Mcp)
}

func validImportSession(session *generated.LocalConnectorImportSession) bool {
	if session == nil || len(session.Messages) == 0 || len(session.Messages) > 200 {
		return false
	}
	for _, msg := range session.Messages {
		if (msg.Role != "user" && msg.Role != "assistant") || strings.TrimSpace(msg.Text) == "" {
			return false
		}
	}
	return true
}

func validImportMCP(mcp generated.LocalConnectorImportMCP) bool {
	switch mcp.Transport {
	case "http", "sse", "stdio":
		return true
	default:
		return false
	}
}
