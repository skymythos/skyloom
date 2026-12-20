package artifactruntime

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"time"
)

// ReconcileRequest 携带声明式的 SkyBot 已安装能力期望快照及单调版本。
type ReconcileRequest struct {
	Revision      uint64  `json:"revision"`
	DesiredDigest string  `json:"desiredDigest"`
	Payload       Payload `json:"payload"`
}

// ReconcileStatus 表示运行环境当前已应用的能力对账状态。
type ReconcileStatus struct {
	Revision      uint64             `json:"revision"`
	AppliedDigest string             `json:"appliedDigest"`
	Status        InstallationStatus `json:"status"`
	ErrorCode     string             `json:"errorCode,omitempty"`
	UpdatedAt     time.Time          `json:"updatedAt"`
}

// EncodeReconcileRequest 校验并序列化声明式对账请求；允许空配置列表以支持全部卸载或停用。
func EncodeReconcileRequest(request ReconcileRequest) ([]byte, error) {
	if err := validateReconcileRequest(request); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(request)
	if err != nil || len(encoded) > MaxInstallationPayloadBytes+4096 {
		return nil, ErrPayload
	}
	return encoded, nil
}

// DecodeReconcileRequest 严格解码并校验声明式对账请求，拒绝未知字段或超限载荷。
func DecodeReconcileRequest(raw []byte) (ReconcileRequest, error) {
	if len(raw) == 0 || len(raw) > MaxInstallationPayloadBytes+4096 {
		return ReconcileRequest{}, ErrPayload
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var request ReconcileRequest
	if decoder.Decode(&request) != nil {
		return ReconcileRequest{}, ErrPayload
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return ReconcileRequest{}, ErrPayload
	}
	if err := validateReconcileRequest(request); err != nil {
		return ReconcileRequest{}, err
	}
	return request, nil
}

func validateReconcileRequest(request ReconcileRequest) error {
	if request.Revision == 0 || !validSHA256Hex(request.DesiredDigest) {
		return ErrPayload
	}
	if request.Payload.EnvironmentID == "" || len(request.Payload.Configurations) > 64 {
		return ErrPayload
	}
	return validatePayloadEntries(request.Payload.Configurations)
}

func validSHA256Hex(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32
}
