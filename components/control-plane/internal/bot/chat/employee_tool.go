package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

// employeeResourceKind 是员工定义草稿在动作回执里的资源种类。
const employeeResourceKind = "employee_definition"

// employeeDraftResourceKind 只记录用户已将建议填入表单，不声明持久化员工资源。
const employeeDraftResourceKind = "employee_draft"

const (
	employeeNameMaxRunes            = 80
	employeeDescriptionMaxRunes     = 500
	employeeInstructionsMaxRunes    = 65536
	employeeInstructionsMaxBytes    = 256 << 10
	employeeProposalPayloadMaxBytes = 256 << 10
	employeeCapabilityRefsMax       = 32
)

var (
	employeeCapabilityNamePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,127}$`)
	employeeCapabilityDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ProposalEmployeeInput 是助手填写员工创建表单的内容。助手给出建议值，能力引用
// 可按员工职责预填；用户仍可在表单里调整并最终保存，模型与范围也由用户选择。
type ProposalEmployeeInput struct {
	Summary        string                  `json:"summary"`
	Name           string                  `json:"name"`
	Description    string                  `json:"description,omitempty"`
	Instructions   string                  `json:"instructions,omitempty"`
	CapabilityRefs []EmployeeCapabilityRef `json:"capabilityRefs,omitempty"`
}

// ProposeEmployee 只保存一份待确认的员工创建表单；员工草稿由用户提交表单后创建。
// 资源名在提案时确定并写进载荷，回执校验据此确认创建出的草稿属于这份提案。
func (tool *AuthorizedProposalTool) ProposeEmployee(ctx context.Context, input ProposalEmployeeInput) (ActionProposal, error) {
	name, description, instructions := strings.TrimSpace(input.Name), strings.TrimSpace(input.Description), strings.TrimSpace(input.Instructions)
	refs := normalizeEmployeeCapabilityRefs(input.CapabilityRefs)
	if tool == nil || tool.service == nil || strings.TrimSpace(input.Summary) == "" || !validEmployeeFields(name, description, instructions) || !validEmployeeCapabilityRefs(refs) {
		return ActionProposal{}, ErrInvalid
	}
	assetName, err := newID("agent-")
	if err != nil {
		return ActionProposal{}, err
	}
	payload := map[string]any{"workspaceId": tool.workspaceID, "assetName": assetName, "displayName": name}
	if description != "" {
		payload["description"] = description
	}
	if instructions != "" {
		payload["instructions"] = instructions
	}
	if len(refs) > 0 {
		payload["capabilityRefs"] = refs
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ActionProposal{}, ErrInvalid
	}
	return tool.service.Propose(ctx, ProposeActionRequest{ConversationID: tool.conversationID, TurnID: tool.turnID, WorkspaceID: tool.workspaceID, UserID: tool.userID, Kind: ActionEmployeeCreate, Summary: input.Summary, Payload: encoded})
}

func validEmployeeFields(name, description, instructions string) bool {
	return name != "" && utf8.RuneCountInString(name) <= employeeNameMaxRunes && utf8.RuneCountInString(description) <= employeeDescriptionMaxRunes && utf8.RuneCountInString(instructions) <= employeeInstructionsMaxRunes && len(instructions) <= employeeInstructionsMaxBytes
}

// normalizeEmployeeCapabilityRefs 只规范空白和摘要大小写；是否真实可见仍由服务端
// 目录校验决定，不能用规范化代替授权。
func normalizeEmployeeCapabilityRefs(refs []EmployeeCapabilityRef) []EmployeeCapabilityRef {
	if len(refs) == 0 {
		return nil
	}
	result := make([]EmployeeCapabilityRef, 0, len(refs))
	for _, ref := range refs {
		digest := strings.ToLower(strings.TrimSpace(ref.Digest))
		if digest != "" && !strings.HasPrefix(digest, "sha256:") {
			digest = "sha256:" + digest
		}
		result = append(result, EmployeeCapabilityRef{
			Kind: strings.TrimSpace(ref.Kind), Name: strings.TrimSpace(ref.Name), Version: strings.TrimSpace(ref.Version),
			Digest: digest, AssetID: strings.TrimSpace(ref.AssetID),
		})
	}
	return result
}

func validEmployeeCapabilityRefs(refs []EmployeeCapabilityRef) bool {
	if len(refs) > employeeCapabilityRefsMax {
		return false
	}
	seen := employeeCapabilityRefSet{refs: map[string]struct{}{}, assets: map[string]struct{}{}, skillNames: map[string]struct{}{}}
	for _, ref := range refs {
		if !validEmployeeCapabilityRef(ref) || !seen.add(ref) {
			return false
		}
	}
	return true
}

func validEmployeeCapabilityRef(ref EmployeeCapabilityRef) bool {
	if ref.Kind != "skill" && ref.Kind != "mcp" || !employeeCapabilityNamePattern.MatchString(ref.Name) || ref.Version == "latest" || !versioned.ValidSemVer(ref.Version) || !employeeCapabilityDigestPattern.MatchString(ref.Digest) {
		return false
	}
	if ref.AssetID == "" {
		return true
	}
	if len(ref.AssetID) > 256 {
		return false
	}
	if _, err := uuid.Parse(ref.AssetID); err == nil {
		return true
	}
	return capabilityregistry.ValidCapabilityID(ref.AssetID)
}

type employeeCapabilityRefSet struct {
	refs       map[string]struct{}
	assets     map[string]struct{}
	skillNames map[string]struct{}
}

func (seen *employeeCapabilityRefSet) add(ref EmployeeCapabilityRef) bool {
	key := ref.Kind + "\x00" + ref.Name + "\x00" + ref.Version + "\x00" + ref.Digest + "\x00" + ref.AssetID
	if _, duplicate := seen.refs[key]; duplicate {
		return false
	}
	seen.refs[key] = struct{}{}
	if ref.AssetID != "" {
		if _, duplicate := seen.assets[ref.AssetID]; duplicate {
			return false
		}
		seen.assets[ref.AssetID] = struct{}{}
	}
	if ref.Kind == "skill" {
		if _, duplicate := seen.skillNames[ref.Name]; duplicate {
			return false
		}
		seen.skillNames[ref.Name] = struct{}{}
	}
	return true
}

func validEmployeeFormPayload(payload json.RawMessage, workspaceID string) bool {
	if !validBoundedJSONObject(payload, employeeProposalPayloadMaxBytes) {
		return false
	}
	var request struct {
		WorkspaceID    string                  `json:"workspaceId"`
		AssetName      string                  `json:"assetName"`
		DisplayName    string                  `json:"displayName"`
		Description    string                  `json:"description,omitempty"`
		Instructions   string                  `json:"instructions,omitempty"`
		CapabilityRefs []EmployeeCapabilityRef `json:"capabilityRefs,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return false
	}
	return request.WorkspaceID == workspaceID && strings.HasPrefix(request.AssetName, "agent-") && validEmployeeFields(strings.TrimSpace(request.DisplayName), request.Description, request.Instructions) && validEmployeeCapabilityRefs(request.CapabilityRefs)
}

func validBoundedJSONObject(payload json.RawMessage, maxBytes int) bool {
	trimmed := bytes.TrimSpace(payload)
	return len(trimmed) > 0 && len(trimmed) <= maxBytes && trimmed[0] == '{' && json.Valid(trimmed)
}

// employeeCapabilityRefsFromPayload 读取已通过 validEmployeeFormPayload 的载荷。
func employeeCapabilityRefsFromPayload(payload json.RawMessage) []EmployeeCapabilityRef {
	var request struct {
		CapabilityRefs []EmployeeCapabilityRef `json:"capabilityRefs,omitempty"`
	}
	if json.Unmarshal(payload, &request) != nil {
		return nil
	}
	return request.CapabilityRefs
}

// EmployeeDefinitionReader 读取当前用户可见的员工定义草稿。
type EmployeeDefinitionReader interface {
	Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
}

// EmployeeReceiptVerifier 确认回执里的员工定义确实是这份提案对应的、由当前用户创建的草稿。
type EmployeeReceiptVerifier struct {
	assets EmployeeDefinitionReader
}

func NewEmployeeReceiptVerifier(assets EmployeeDefinitionReader) (*EmployeeReceiptVerifier, error) {
	if assets == nil {
		return nil, ErrInvalid
	}
	return &EmployeeReceiptVerifier{assets: assets}, nil
}

func (verifier *EmployeeReceiptVerifier) VerifyActionReceipt(ctx context.Context, principal identity.Principal, proposal ActionProposal, result ActionResult) (ActionResult, error) {
	if verifier == nil || verifier.assets == nil {
		return ActionResult{}, ErrInvalid
	}
	assetName, ok := employeeProposalAssetName(proposal)
	if result.ResourceKind == employeeDraftResourceKind {
		if !ok || proposal.UserID != principal.SubjectID || result.ResourceID != proposal.ID {
			return ActionResult{}, ErrInvalid
		}
		return ActionResult{ResourceKind: employeeDraftResourceKind, ResourceID: proposal.ID}, nil
	}
	if !ok || !employeeReceiptClaimed(principal, proposal, result) {
		return ActionResult{}, ErrInvalid
	}
	asset, err := verifier.assets.Get(ctx, principal, result.ResourceID)
	if err != nil {
		return ActionResult{}, err
	}
	if asset.Kind != assetlibrary.KindAgent || asset.Name != assetName || asset.AuthorUserID != principal.SubjectID {
		return ActionResult{}, ErrInvalid
	}
	return ActionResult{ResourceKind: employeeResourceKind, ResourceID: asset.ID, Link: fmt.Sprintf("/w/%s/my-ai/agents/%s", proposal.WorkspaceID, asset.ID)}, nil
}

// employeeReceiptClaimed 检查回执声明的是当前用户这份提案的员工定义资源。
func employeeReceiptClaimed(principal identity.Principal, proposal ActionProposal, result ActionResult) bool {
	return proposal.UserID == principal.SubjectID && result.ResourceKind == employeeResourceKind && result.ResourceID != ""
}

// employeeProposalAssetName 返回 employee.create 提案在载荷里固定的草稿资源名。
func employeeProposalAssetName(proposal ActionProposal) (string, bool) {
	var payload struct {
		AssetName string `json:"assetName"`
	}
	if proposal.Kind != ActionEmployeeCreate || json.Unmarshal(proposal.Payload, &payload) != nil {
		return "", false
	}
	return payload.AssetName, payload.AssetName != ""
}

// ActionReceiptVerifiersByKind 按提案种类选择回执校验器。
type ActionReceiptVerifiersByKind map[ActionKind]ActionReceiptVerifier

func (verifiers ActionReceiptVerifiersByKind) VerifyActionReceipt(ctx context.Context, principal identity.Principal, proposal ActionProposal, result ActionResult) (ActionResult, error) {
	verifier := verifiers[proposal.Kind]
	if verifier == nil {
		return ActionResult{}, ErrInvalid
	}
	return verifier.VerifyActionReceipt(ctx, principal, proposal, result)
}
