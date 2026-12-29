package skillworkspace

import (
	"errors"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

var (
	ErrInvalid          = errors.New("invalid Skill draft")
	ErrNotFound         = errors.New("Skill draft not found")
	ErrForbidden        = errors.New("Skill draft access forbidden")
	ErrRevisionConflict = errors.New("Skill draft revision conflict")
	namePattern         = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
)

// BundleValidationError 携带 Skill ZIP 或包结构校验的具体条目明细，并包装 ErrInvalid 以保持错误身份兼容。
type BundleValidationError struct {
	Issues []skillbundle.ValidationIssue
}

func (e *BundleValidationError) Error() string {
	if e == nil || len(e.Issues) == 0 {
		return ErrInvalid.Error()
	}
	parts := make([]string, 0, len(e.Issues))
	for _, issue := range e.Issues {
		if issue.Path != "" {
			parts = append(parts, issue.Path+": "+issue.Message)
		} else {
			parts = append(parts, issue.Message)
		}
	}
	return strings.Join(parts, "; ")
}

func (e *BundleValidationError) Unwrap() error { return ErrInvalid }

type SourceKind string

const (
	SourcePlatform SourceKind = "platform"
	SourceZIP      SourceKind = "zip"
)

type File struct {
	Path      string `json:"path"`
	Data      []byte `json:"data"`
	Mode      uint32 `json:"mode"`
	MediaType string `json:"mediaType,omitempty"`
}

type UploadEvidence struct {
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

type Validation struct {
	Valid           bool     `json:"valid"`
	Name            string   `json:"name,omitempty"`
	Description     string   `json:"description,omitempty"`
	Version         string   `json:"version,omitempty"`
	RequiredSecrets []string `json:"requiredSecrets,omitempty"`
	SHA256          string   `json:"sha256,omitempty"`
	Size            int64    `json:"size,omitempty"`
	Errors          []string `json:"errors"`
	Warnings        []string `json:"warnings"`
}

type Draft struct {
	ID              string                   `json:"id"`
	Scope           capabilityregistry.Scope `json:"scope"`
	WorkspaceID     string                   `json:"workspaceId,omitempty"`
	OwnerUserID     string                   `json:"ownerUserId,omitempty"`
	Name            string                   `json:"name"`
	DisplayName     string                   `json:"displayName"`
	Owner           string                   `json:"owner"`
	SourceKind      SourceKind               `json:"sourceKind"`
	UploadEvidence  *UploadEvidence          `json:"uploadEvidence,omitempty"`
	Files           []File                   `json:"files"`
	RuntimeRevision uint64                   `json:"runtimeRevision,omitempty"`
	Revision        uint64                   `json:"revision"`
	CreatedAt       time.Time                `json:"createdAt"`
	UpdatedBy       string                   `json:"updatedBy"`
	UpdatedAt       time.Time                `json:"updatedAt"`
	Validation      *Validation              `json:"validation,omitempty"`
}

type DraftSummary struct {
	ID          string                   `json:"id"`
	Scope       capabilityregistry.Scope `json:"scope"`
	WorkspaceID string                   `json:"workspaceId,omitempty"`
	OwnerUserID string                   `json:"ownerUserId,omitempty"`
	Name        string                   `json:"name"`
	DisplayName string                   `json:"displayName"`
	Owner       string                   `json:"owner"`
	SourceKind  SourceKind               `json:"sourceKind"`
	Revision    uint64                   `json:"revision"`
	CreatedAt   time.Time                `json:"createdAt"`
	UpdatedBy   string                   `json:"updatedBy"`
	UpdatedAt   time.Time                `json:"updatedAt"`
	Validation  *Validation              `json:"validation,omitempty"`
	Unpublished bool                     `json:"unpublished,omitempty"`
}

type ListRequest struct {
	WorkspaceID     string `json:"workspaceId"`
	IncludeInternal bool   `json:"includeInternal,omitempty"`
}

type CreateRequest struct {
	Scope       capabilityregistry.Scope `json:"scope"`
	WorkspaceID string                   `json:"workspaceId,omitempty"`
	Name        string                   `json:"name"`
	DisplayName string                   `json:"displayName"`
	Owner       string                   `json:"owner"`
}

// RestoreRequest creates a new editable Draft from the latest active immutable
// Release. It is deliberately a command: reading a Release must never create
// mutable workspace state as a side effect.
type RestoreRequest struct {
	Scope       capabilityregistry.Scope `json:"scope"`
	WorkspaceID string                   `json:"workspaceId"`
	Name        string                   `json:"name"`
}

type GetRequest struct {
	WorkspaceID  string `json:"workspaceId"`
	CapabilityID string `json:"capabilityId"`
}

type DeleteRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	CapabilityID     string `json:"capabilityId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// UnpublishRequest only fences Registry publication state. Workspace drafts
// are separate mutable documents and are intentionally not read or written by
// this command.
type UnpublishRequest struct {
	Scope               capabilityregistry.Scope `json:"scope"`
	WorkspaceID         string                   `json:"workspaceId"`
	Name                string                   `json:"name"`
	ExpectedTagRevision uint64                   `json:"expectedTagRevision"`
}

type SaveFileRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	CapabilityID     string `json:"capabilityId"`
	Path             string `json:"path"`
	DataBase64       string `json:"dataBase64"`
	MediaType        string `json:"mediaType,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type DeleteFileRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	CapabilityID     string `json:"capabilityId"`
	Path             string `json:"path"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type UploadZIPRequest struct {
	Scope         capabilityregistry.Scope `json:"scope"`
	WorkspaceID   string                   `json:"workspaceId,omitempty"`
	Name          string                   `json:"name"`
	DisplayName   string                   `json:"displayName"`
	Owner         string                   `json:"owner"`
	Filename      string                   `json:"filename"`
	ArchiveBase64 string                   `json:"archiveBase64"`
}

type ValidateRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	CapabilityID     string `json:"capabilityId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type PublishRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	CapabilityID     string `json:"capabilityId"`
	Version          string `json:"version"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type PublishResult struct {
	Draft      Draft                         `json:"draft"`
	Capability capabilityregistry.Capability `json:"capability"`
}

func capabilityID(scope capabilityregistry.Scope, workspaceID, name string) string {
	return string(scope) + ":" + workspaceID + ":skill:" + name
}

func activeDraftIdentity(value Draft) bool {
	return (value.Scope == capabilityregistry.ScopePublic || value.Scope == capabilityregistry.ScopeWorkspace) && capabilityregistry.ValidCapabilityID(value.ID)
}

func validateCreate(request CreateRequest) error {
	if request.Scope != capabilityregistry.ScopePublic && request.Scope != capabilityregistry.ScopeWorkspace || request.WorkspaceID == "" || !namePattern.MatchString(request.Name) || strings.TrimSpace(request.DisplayName) == "" || strings.TrimSpace(request.Owner) == "" {
		return ErrInvalid
	}
	return nil
}

func validPath(value string) bool {
	return value != "" && len(value) <= 512 && !strings.HasPrefix(value, "/") && !strings.Contains(value, "\\") && path.Clean(value) == value && value != "." && value != ".." && !strings.HasPrefix(value, "../") && value != ".git" && !strings.HasPrefix(value, ".git/")
}

func validDirectoryPath(value string) bool {
	trimmed, ok := strings.CutSuffix(value, "/")
	return ok && trimmed != "SKILL.md" && validPath(trimmed)
}

func matchesDeletedPath(filePath, target string) bool {
	if strings.HasSuffix(target, "/") {
		return strings.HasPrefix(filePath, target)
	}
	return filePath == target
}

func normalizeFiles(files []File) []File {
	result := append([]File(nil), files...)
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result
}

func validationFromResult(result skillbundle.Result, compileErr error) Validation {
	var requiredSecrets []string
	for _, f := range result.Files {
		if f.Path == "SKILL.md" {
			requiredSecrets, _ = skillbundle.ExtractRequiredSecrets(f.Content)
			break
		}
	}
	validation := Validation{
		Valid:           compileErr == nil && result.Report.Valid,
		Name:            result.Metadata.Name,
		Description:     result.Metadata.Description,
		Version:         result.Metadata.Version,
		RequiredSecrets: requiredSecrets,
		SHA256:          result.SHA256,
		Size:            int64(len(result.Archive)),
		Errors:          []string{},
		Warnings:        []string{},
	}
	for _, issue := range result.Report.Errors {
		validation.Errors = append(validation.Errors, issueMessage(issue))
	}
	for _, issue := range result.Report.Warnings {
		validation.Warnings = append(validation.Warnings, issueMessage(issue))
	}
	return validation
}

func issueMessage(issue skillbundle.ValidationIssue) string {
	if issue.Path == "" {
		return issue.Code + ": " + issue.Message
	}
	return issue.Path + ": " + issue.Message
}
