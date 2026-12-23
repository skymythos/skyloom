package employeelearning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ExecutableReader 重新鉴权并读取固定私有脚本；代码只在发布脚本草稿时进入内存。
type ExecutableReader interface {
	ReadExecutable(context.Context, iam.Principal, employee.ExecutableMethod) ([]byte, error)
}

func executableIdentity(method *employee.ExecutableMethod) string {
	if method == nil {
		return ""
	}
	raw, _ := json.Marshal(method)
	var normalized any
	if json.Unmarshal(raw, &normalized) != nil {
		return ""
	}
	raw, _ = json.Marshal(normalized)
	return stable(string(raw))
}

func executableRevision(method *employee.ExecutableMethod) string {
	if method == nil {
		return ""
	}
	copy := *method
	copy.ArtifactRef = ""
	return executableIdentity(&copy)
}

func cloneExecutable(method *employee.ExecutableMethod) *employee.ExecutableMethod {
	if method == nil {
		return nil
	}
	copy := *method
	copy.InputSchema = slices.Clone(method.InputSchema)
	copy.RequiredTools = slices.Clone(method.RequiredTools)
	return &copy
}

func validDigest(value string) bool {
	raw := strings.TrimPrefix(value, "sha256:")
	decoded, err := hex.DecodeString(raw)
	return err == nil && len(decoded) == sha256.Size
}

func validateExecutable(method employee.ExecutableMethod) error {
	if method.ArtifactRef == "" || method.EntryPoint == "" || method.SDKVersion == "" {
		return employee.ErrInvalid
	}
	if !validDigest(method.SourceDigest) || !validDigest(method.CompiledDigest) || !validDigest(method.RuntimeDigest) {
		return employee.ErrInvalid
	}
	return validateExecutableInputs(method.InputSchema, method.RequiredTools)
}

func validateExecutableInputs(inputSchema json.RawMessage, tools []string) error {
	var schema map[string]json.RawMessage
	if json.Unmarshal(inputSchema, &schema) != nil || schema == nil {
		return employee.ErrInvalid
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		if strings.TrimSpace(tool) == "" || seen[tool] {
			return employee.ErrInvalid
		}
		seen[tool] = true
	}
	return nil
}

func validateExecutableSource(source Source, method *employee.ExecutableMethod) error {
	diagnostic := source.DiagnosticExecutionID != "" || source.DiagnosticDelegationID != ""
	if diagnostic && (source.DiagnosticExecutionID == "" || source.DiagnosticDelegationID == "" || source.DelegationID != "") {
		return employee.ErrInvalid
	}
	if method != nil {
		if !diagnostic {
			return employee.ErrInvalid
		}
		return validateExecutable(*method)
	}
	return nil
}

func evidenceID(emp string, source Source) string {
	id := stable(emp, source.WorkspaceID, source.ConversationID, source.TurnID)
	if source.DiagnosticExecutionID != "" {
		return stable(id, "diagnostic", source.DiagnosticDelegationID, source.DiagnosticExecutionID)
	}
	return id
}

func evidenceMatches(emp string, e Evidence, resolved ResolvedSource) bool {
	return e.ID == evidenceID(emp, e.Source) && e.WorkID == resolved.WorkID && e.Outcome == resolved.Outcome &&
		e.Fingerprint == sourceFingerprint(emp, e.Source, resolved) && executableIdentity(e.Executable) == executableIdentity(resolved.Executable)
}

// ReadExecutable 为 Formation 提供固定脚本正文，拒绝私有对象被替换后的旧引用。
func (s *Service) ReadExecutable(ctx context.Context, p iam.Principal, method employee.ExecutableMethod) ([]byte, error) {
	if err := validateExecutable(method); err != nil {
		return nil, err
	}
	reader, ok := s.cfg.Sources.(ExecutableReader)
	if !ok {
		return nil, employee.ErrUnavailable
	}
	code, err := reader.ReadExecutable(ctx, p, method)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(code)
	if hex.EncodeToString(digest[:]) != strings.TrimPrefix(method.SourceDigest, "sha256:") {
		return nil, employee.ErrRevisionConflict
	}
	return code, nil
}

func (s *Service) validateExecutableEntries(ctx context.Context, p iam.Principal, entries []employee.Experience) error {
	for _, entry := range entries {
		if entry.Executable == nil {
			continue
		}
		if entry.State != "active" {
			return employee.ErrNotReady
		}
		if _, err := s.ReadExecutable(ctx, p, *entry.Executable); err != nil {
			return err
		}
	}
	return nil
}
