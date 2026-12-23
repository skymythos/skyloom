package skillworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

const maxFileBytes = 1 << 20

type Service struct {
	repository Repository
	compiler   *skillbundle.Compiler
	registry   capabilityregistry.Service
	now        func() time.Time
}

func New(repository Repository, registries ...capabilityregistry.Service) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		return nil, err
	}
	service := &Service{repository: repository, compiler: compiler, now: time.Now}
	if len(registries) > 0 {
		service.registry = registries[0]
	}
	return service, nil
}

func (s *Service) UploadZIP(ctx context.Context, principal identity.Principal, request UploadZIPRequest) (Draft, error) {
	request.Name = strings.TrimSpace(request.Name)
	request.DisplayName = strings.TrimSpace(request.DisplayName)
	request.Owner = strings.TrimSpace(request.Owner)
	if !canEditScope(principal, request.Scope, request.WorkspaceID) {
		return Draft{}, ErrForbidden
	}
	archive, files, compiled, resolved, err := s.resolveZIPUpload(request)
	if err != nil {
		return Draft{}, err
	}
	request = resolved
	digest := sha256.Sum256(archive)
	value := Draft{ID: capabilityID(request.Scope, request.WorkspaceID, request.Name), Scope: request.Scope, WorkspaceID: request.WorkspaceID, OwnerUserID: principal.SubjectID, Name: request.Name, DisplayName: request.DisplayName, Owner: request.Owner, SourceKind: SourceZIP, UploadEvidence: &UploadEvidence{Filename: strings.TrimSpace(request.Filename), SHA256: hex.EncodeToString(digest[:]), Size: int64(len(archive))}, Files: workspaceFiles(files), CreatedAt: s.now().UTC()}
	validation := validationFromResult(compiled, nil)
	value.Validation = &validation
	value.ID, err = s.savedIdentity(ctx, principal, value)
	if err != nil {
		return Draft{}, err
	}
	expectedRevision := uint64(0)
	existing, loadErr := s.repository.Load(ctx, value.ID)
	if loadErr == nil {
		if !canEditDraft(principal, existing) {
			return Draft{}, ErrForbidden
		}
		expectedRevision = existing.Revision
		value.OwnerUserID, value.CreatedAt = existing.OwnerUserID, existing.CreatedAt
	} else if !errors.Is(loadErr, ErrNotFound) {
		return Draft{}, loadErr
	}
	return s.storeCurrentWithVersion(ctx, principal, value, expectedRevision, zipPreferredVersion(compiled.Metadata.Version))
}

func (s *Service) resolveZIPUpload(request UploadZIPRequest) ([]byte, []skillbundle.File, skillbundle.Result, UploadZIPRequest, error) {
	archive, err := base64.StdEncoding.DecodeString(request.ArchiveBase64)
	if err != nil {
		return nil, nil, skillbundle.Result{}, request, &BundleValidationError{Issues: []skillbundle.ValidationIssue{{Code: skillbundle.CodeInvalidArchive, Message: "ZIP Base64 内容无法解码"}}}
	}
	files, report := s.compiler.ReadImportZIP(archive)
	if !report.Valid {
		return nil, nil, skillbundle.Result{}, request, &BundleValidationError{Issues: report.Errors}
	}
	compiled, compileErr := s.compiler.Compile(files)
	resolvedRequest, metaErr := resolveZIPUploadMetadata(request, compiled, compileErr)
	if metaErr != nil {
		return nil, nil, skillbundle.Result{}, resolvedRequest, metaErr
	}
	if compileErr != nil || !compiled.Report.Valid {
		return nil, nil, skillbundle.Result{}, resolvedRequest, compiledIssueOrFallback(compiled, skillbundle.ValidationIssue{
			Code:    skillbundle.CodeInvalidFrontmatter,
			Path:    "SKILL.md",
			Message: "ZIP 内容不符合 Skill Bundle 规范",
		})
	}
	return archive, files, compiled, resolvedRequest, nil
}

func resolveZIPUploadMetadata(request UploadZIPRequest, compiled skillbundle.Result, compileErr error) (UploadZIPRequest, error) {
	finalName := request.Name
	if compileErr == nil && compiled.Metadata.Name != "" {
		if request.DisplayName == "" || request.DisplayName == request.Name {
			request.DisplayName = compiled.Metadata.Name
		}
		finalName = compiled.Metadata.Name
	}
	if !namePattern.MatchString(finalName) {
		return request, compiledIssueOrFallback(compiled, skillbundle.ValidationIssue{
			Code:    skillbundle.CodeInvalidFrontmatter,
			Path:    "SKILL.md",
			Message: fmt.Sprintf("Skill 名称 %q 须以小写字母开头，仅含小写字母、数字或连字符（1~63 字符）", finalName),
		})
	}
	request.Name = finalName
	if request.DisplayName == "" {
		request.DisplayName = finalName
	}
	if validateCreate(CreateRequest{Scope: request.Scope, WorkspaceID: request.WorkspaceID, Name: request.Name, DisplayName: request.DisplayName, Owner: request.Owner}) != nil {
		return request, compiledIssueOrFallback(compiled, skillbundle.ValidationIssue{
			Code:    skillbundle.CodeInvalidFrontmatter,
			Message: "缺少必填的 Skill 展示名或维护者信息",
		})
	}
	return request, nil
}

func compiledIssueOrFallback(compiled skillbundle.Result, fallback skillbundle.ValidationIssue) error {
	if len(compiled.Report.Errors) > 0 {
		return &BundleValidationError{Issues: compiled.Report.Errors}
	}
	return &BundleValidationError{Issues: []skillbundle.ValidationIssue{fallback}}
}

func (s *Service) Validate(ctx context.Context, principal identity.Principal, request ValidateRequest) (Draft, error) {
	value, err := s.Get(ctx, principal, GetRequest{WorkspaceID: request.WorkspaceID, CapabilityID: request.CapabilityID})
	if err != nil {
		return Draft{}, err
	}
	if value.Revision != request.ExpectedRevision {
		return Draft{}, ErrRevisionConflict
	}
	compiled, compileErr := s.compiler.Compile(bundleFiles(value.Files))
	validation := validationFromResult(compiled, compileErr)
	value.Validation = &validation
	return value, nil
}

func (s *Service) Publish(ctx context.Context, principal identity.Principal, request PublishRequest) (PublishResult, error) {
	if s.registry == nil {
		return PublishResult{}, ErrInvalid
	}
	value, err := s.Get(ctx, principal, GetRequest{WorkspaceID: request.WorkspaceID, CapabilityID: request.CapabilityID})
	if err != nil {
		return PublishResult{}, err
	}
	if value.Revision != request.ExpectedRevision {
		return PublishResult{}, ErrRevisionConflict
	}
	compiled, err := s.compiler.Compile(bundleFiles(value.Files))
	if strings.TrimSpace(request.Version) == "" {
		request.Version = compiled.Metadata.Version
		if request.Version == "" {
			request.Version = "1.0.0"
		}
	}
	if err != nil || compiled.Metadata.Name != value.Name || compiled.Metadata.Version != "" && compiled.Metadata.Version != request.Version {
		return PublishResult{}, ErrInvalid
	}
	registryDraftRevision, registryTagRevision := uint64(0), uint64(0)
	existing, loadErr := s.registry.GetManaged(ctx, principal, value.Scope, value.WorkspaceID, capabilityregistry.KindSkill, value.Name)
	if loadErr == nil {
		if res, ok, pubErr := s.idempotentPublishResult(ctx, principal, value, existing, request.Version, compiled); ok || pubErr != nil {
			return res, pubErr
		}
		registryTagRevision = existing.TagRevision
		if existing.Draft != nil {
			registryDraftRevision = existing.Draft.Revision
		}
	} else if !errors.Is(loadErr, capabilityregistry.ErrNotFound) {
		return PublishResult{}, loadErr
	}
	manifest := fmt.Sprintf("apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: %s\n  owner: %s\n  version: %s\nsource:\n  type: %s\n  draftRevision: %d\n  treeSha256: %s\n", value.Name, yamlScalar(value.Owner), request.Version, value.SourceKind, value.Revision, compiled.SHA256)
	if value.UploadEvidence != nil {
		manifest += fmt.Sprintf("  uploadSha256: %s\n", value.UploadEvidence.SHA256)
	}
	capability, err := s.registry.SaveDraft(ctx, principal, capabilityregistry.SaveDraftRequest{Scope: value.Scope, WorkspaceID: value.WorkspaceID, Kind: capabilityregistry.KindSkill, Name: value.Name, DisplayName: value.DisplayName, Manifest: manifest, BlobBase64: base64.StdEncoding.EncodeToString(compiled.Archive), ExpectedRevision: registryDraftRevision})
	if err != nil {
		return PublishResult{}, err
	}
	capability, err = s.registry.Publish(ctx, principal, capabilityregistry.PublishRequest{Scope: value.Scope, WorkspaceID: value.WorkspaceID, Kind: capabilityregistry.KindSkill, Name: value.Name, Version: request.Version, ExpectedRevision: capability.Draft.Revision, ExpectedTagRevision: registryTagRevision, UpdateLatest: true})
	if err != nil {
		return PublishResult{}, err
	}
	validation := validationFromResult(compiled, nil)
	value.Validation = &validation
	return PublishResult{Draft: value, Capability: capability}, nil
}

func (s *Service) Create(ctx context.Context, principal identity.Principal, request CreateRequest) (Draft, error) {
	request.Name = strings.TrimSpace(request.Name)
	request.DisplayName = strings.TrimSpace(request.DisplayName)
	request.Owner = strings.TrimSpace(request.Owner)
	if validateCreate(request) != nil || !canEditScope(principal, request.Scope, request.WorkspaceID) {
		return Draft{}, ErrForbidden
	}
	content := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n# %s\n", request.Name, yamlScalar(request.DisplayName), request.DisplayName)
	value := Draft{ID: capabilityID(request.Scope, request.WorkspaceID, request.Name), Scope: request.Scope, WorkspaceID: request.WorkspaceID, OwnerUserID: principal.SubjectID, Name: request.Name, DisplayName: request.DisplayName, Owner: request.Owner, SourceKind: SourcePlatform, Files: []File{{Path: "SKILL.md", Data: []byte(content), Mode: 0o644, MediaType: "text/markdown"}}, CreatedAt: s.now().UTC()}
	id, err := s.savedIdentity(ctx, principal, value)
	if err != nil {
		return Draft{}, err
	}
	value.ID = id
	return s.storeCurrent(ctx, principal, value, 0)
}

// Restore copies the complete compiler-verified latest Release tree into a new
// workspace Draft. InstallableSkillBundle retains binary data and POSIX modes,
// unlike the Console-oriented release viewer which intentionally projects text.
func (s *Service) Restore(ctx context.Context, principal identity.Principal, request RestoreRequest) (Draft, error) {
	if s.registry == nil {
		return Draft{}, ErrInvalid
	}
	request.Name = strings.TrimSpace(request.Name)
	capabilityWorkspaceID := request.WorkspaceID
	if validateCreate(CreateRequest{Scope: request.Scope, WorkspaceID: capabilityWorkspaceID, Name: request.Name, DisplayName: request.Name, Owner: "restore"}) != nil || !canEditScope(principal, request.Scope, capabilityWorkspaceID) || strings.TrimSpace(request.WorkspaceID) == "" {
		return Draft{}, ErrForbidden
	}
	capability, err := s.registry.GetManaged(ctx, principal, request.Scope, capabilityWorkspaceID, capabilityregistry.KindSkill, request.Name)
	if err != nil {
		return Draft{}, err
	}
	version := editableCapabilityVersion(capability)
	if version == "" {
		return Draft{}, ErrNotFound
	}
	bundle, err := s.registry.GetInstallableSkillBundle(ctx, principal, capabilityregistry.ReleaseBundleRequest{WorkspaceID: request.WorkspaceID, CapabilityID: capability.ID, Version: version})
	if err != nil {
		return Draft{}, err
	}
	value := Draft{ID: capability.ID, Scope: request.Scope, WorkspaceID: request.WorkspaceID, RuntimeRevision: capability.SourceRevision, OwnerUserID: capability.OwnerUserID, Name: request.Name, DisplayName: capability.DisplayName, Owner: capability.Owner, SourceKind: SourcePlatform, Files: workspaceFiles(bundle.Files), CreatedAt: capability.CreatedAt, UpdatedBy: principal.SubjectID, UpdatedAt: s.now().UTC()}
	compiled, compileErr := s.compiler.Compile(bundleFiles(value.Files))
	if compileErr != nil {
		return Draft{}, ErrInvalid
	}
	validation := validationFromResult(compiled, compileErr)
	value.Validation = &validation
	return s.repository.Store(ctx, value, 0)
}

func (s *Service) List(ctx context.Context, principal identity.Principal, request ListRequest) ([]DraftSummary, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if request.WorkspaceID == "" {
		return nil, ErrInvalid
	}
	values, err := s.repository.List(ctx, request.WorkspaceID)
	if err != nil {
		return nil, err
	}
	result := make([]DraftSummary, 0, len(values))
	for _, value := range values {
		value, err = editableWorkspaceDraft(principal, value, request.WorkspaceID)
		if err != nil {
			continue
		}
		if value.Scope == capabilityregistry.ScopeWorkspace && value.WorkspaceID != request.WorkspaceID || !canEditDraft(principal, value) {
			continue
		}
		if !request.IncludeInternal && capabilityregistry.IsEmployeeInternalSkill(capabilityregistry.Capability{Kind: capabilityregistry.KindSkill, Name: value.Name, Owner: value.Owner}) {
			continue
		}
		summary := DraftSummary{ID: value.ID, Scope: value.Scope, WorkspaceID: value.WorkspaceID, OwnerUserID: value.OwnerUserID, Name: value.Name, DisplayName: value.DisplayName, Owner: value.Owner, SourceKind: value.SourceKind, Revision: value.Revision, CreatedAt: value.CreatedAt, UpdatedBy: value.UpdatedBy, UpdatedAt: value.UpdatedAt, Validation: value.Validation}
		if s.registry != nil {
			capability, managedErr := s.registry.GetManaged(ctx, principal, value.Scope, value.WorkspaceID, capabilityregistry.KindSkill, value.Name)
			if managedErr != nil && !errors.Is(managedErr, capabilityregistry.ErrNotFound) {
				return nil, managedErr
			}
			if managedErr == nil && len(capability.Releases) > 0 && (capability.Deleted || noActiveReleases(capability.Releases)) {
				summary.Unpublished = true
			}
		}
		result = append(result, summary)
	}
	sort.Slice(result, func(i, j int) bool {
		if !result[i].UpdatedAt.Equal(result[j].UpdatedAt) {
			return result[i].UpdatedAt.After(result[j].UpdatedAt)
		}
		return result[i].ID < result[j].ID
	})
	return result, nil
}

func (s *Service) Get(ctx context.Context, principal identity.Principal, request GetRequest) (Draft, error) {
	value, err := s.repository.Load(ctx, request.CapabilityID)
	if err != nil {
		return Draft{}, err
	}
	value, err = editableWorkspaceDraft(principal, value, request.WorkspaceID)
	if err != nil {
		return Draft{}, err
	}
	privateWorkspaceForbidden := value.Scope == capabilityregistry.ScopeWorkspace && (request.WorkspaceID == "" || request.WorkspaceID != value.WorkspaceID || !principal.IsPlatformAdmin() && !principal.CanAccessWorkspace(request.WorkspaceID))
	if privateWorkspaceForbidden || !canEditDraft(principal, value) {
		return Draft{}, ErrForbidden
	}
	return value, nil
}

func (s *Service) Delete(ctx context.Context, principal identity.Principal, request DeleteRequest) error {
	value, err := s.Get(ctx, principal, GetRequest{WorkspaceID: request.WorkspaceID, CapabilityID: request.CapabilityID})
	if err != nil {
		return err
	}
	if !activeDraftIdentity(value) || value.WorkspaceID == "" && (value.Scope != capabilityregistry.ScopePublic || !principal.IsPlatformAdmin()) || value.WorkspaceID != "" && (value.WorkspaceID != request.WorkspaceID || !identity.CanMaintainResourceContext(ctx, principal, value.WorkspaceID, value.OwnerUserID)) {
		return ErrForbidden
	}
	if value.Revision != request.ExpectedRevision {
		return ErrRevisionConflict
	}
	if repository, ok := s.repository.(deletingRepository); ok {
		return repository.DeleteWith(ctx, value.ID, request.ExpectedRevision, func(Draft) error { return s.deleteCurrent(ctx, principal, value) })
	}
	if err := s.deleteCurrent(ctx, principal, value); err != nil {
		return err
	}
	return s.repository.Delete(ctx, value.ID, request.ExpectedRevision)
}

// Unpublish performs one CAS-protected Registry write. It intentionally does
// not read, delete, or fence the independent workspace Draft.
func (s *Service) Unpublish(ctx context.Context, principal identity.Principal, request UnpublishRequest) error {
	if s.registry == nil {
		return ErrInvalid
	}
	request.Name = strings.TrimSpace(request.Name)
	capabilityWorkspaceID := request.WorkspaceID
	if validateCreate(CreateRequest{Scope: request.Scope, WorkspaceID: capabilityWorkspaceID, Name: request.Name, DisplayName: request.Name, Owner: "unpublish"}) != nil || !canEditScope(principal, request.Scope, capabilityWorkspaceID) {
		return ErrForbidden
	}
	capability, err := s.registry.GetManaged(ctx, principal, request.Scope, capabilityWorkspaceID, capabilityregistry.KindSkill, request.Name)
	if err != nil {
		return err
	}
	if len(capability.Releases) == 0 || capability.TagRevision != request.ExpectedTagRevision {
		return ErrRevisionConflict
	}
	registryDraftRevision := uint64(0)
	if capability.Draft != nil {
		registryDraftRevision = capability.Draft.Revision
	}
	return s.registry.Delete(ctx, principal, capabilityregistry.DeleteRequest{Scope: request.Scope, WorkspaceID: capabilityWorkspaceID, Kind: capabilityregistry.KindSkill, Name: request.Name, ExpectedDraftRevision: registryDraftRevision, ExpectedTagRevision: request.ExpectedTagRevision})
}

func noActiveReleases(releases []capabilityregistry.Release) bool {
	for _, release := range releases {
		if release.YankedAt == nil {
			return false
		}
	}
	return true
}

func (s *Service) SaveFile(ctx context.Context, principal identity.Principal, request SaveFileRequest) (Draft, error) {
	if !validPath(request.Path) {
		return Draft{}, ErrInvalid
	}
	data, err := base64.StdEncoding.DecodeString(request.DataBase64)
	if err != nil || len(data) > maxFileBytes {
		return Draft{}, ErrInvalid
	}
	value, err := s.Get(ctx, principal, GetRequest{WorkspaceID: request.WorkspaceID, CapabilityID: request.CapabilityID})
	if err != nil {
		return Draft{}, err
	}
	if value.Revision != request.ExpectedRevision {
		return Draft{}, ErrRevisionConflict
	}
	mode := uint32(0o644)
	if strings.HasPrefix(request.Path, "scripts/") {
		mode = 0o755
	}
	replaced := false
	for index := range value.Files {
		if value.Files[index].Path == request.Path {
			value.Files[index] = File{Path: request.Path, Data: data, Mode: mode, MediaType: request.MediaType}
			replaced = true
			break
		}
	}
	if !replaced {
		value.Files = append(value.Files, File{Path: request.Path, Data: data, Mode: mode, MediaType: request.MediaType})
	}
	value.Files = normalizeFiles(value.Files)
	value.Validation = nil
	value.UpdatedAt = s.now().UTC()
	return s.storeCurrent(ctx, principal, value, request.ExpectedRevision)
}

func (s *Service) DeleteFile(ctx context.Context, principal identity.Principal, request DeleteFileRequest) (Draft, error) {
	if (!validPath(request.Path) || request.Path == "SKILL.md") && !validDirectoryPath(request.Path) {
		return Draft{}, ErrInvalid
	}
	value, err := s.Get(ctx, principal, GetRequest{WorkspaceID: request.WorkspaceID, CapabilityID: request.CapabilityID})
	if err != nil {
		return Draft{}, err
	}
	if value.Revision != request.ExpectedRevision {
		return Draft{}, ErrRevisionConflict
	}
	files := make([]File, 0, len(value.Files))
	found := false
	for _, file := range value.Files {
		if matchesDeletedPath(file.Path, request.Path) {
			found = true
			continue
		}
		files = append(files, file)
	}
	if !found {
		return Draft{}, ErrNotFound
	}
	value.Files = files
	value.Validation = nil
	value.UpdatedAt = s.now().UTC()
	return s.storeCurrent(ctx, principal, value, request.ExpectedRevision)
}

func canEditScope(principal identity.Principal, scope capabilityregistry.Scope, workspaceID string) bool {
	if scope != capabilityregistry.ScopePublic && scope != capabilityregistry.ScopeWorkspace {
		return false
	}
	if scope == capabilityregistry.ScopePublic && workspaceID == "" {
		return principal.IsPlatformAdmin()
	}
	return principal.CanWriteWorkspace(workspaceID)
}

func canEditDraft(principal identity.Principal, value Draft) bool {
	if !activeDraftIdentity(value) {
		return false
	}
	if value.WorkspaceID == "" {
		return value.Scope == capabilityregistry.ScopePublic && principal.IsPlatformAdmin()
	}
	return principal.CanWriteWorkspace(value.WorkspaceID)
}

func canDeleteDraft(principal identity.Principal, value Draft) bool {
	if !activeDraftIdentity(value) {
		return false
	}
	if value.WorkspaceID == "" {
		return value.Scope == capabilityregistry.ScopePublic && principal.IsPlatformAdmin()
	}
	return principal.CanMaintainResource(value.WorkspaceID, value.OwnerUserID)
}

func yamlScalar(value string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `"`, `\"`) + `"`
}

func bundleFiles(files []File) []skillbundle.File {
	result := make([]skillbundle.File, 0, len(files))
	for _, file := range files {
		result = append(result, skillbundle.File{Path: file.Path, Mode: fs.FileMode(file.Mode), Content: append([]byte(nil), file.Data...)})
	}
	return result
}

func workspaceFiles(files []skillbundle.File) []File {
	result := make([]File, 0, len(files))
	for _, file := range files {
		if file.Mode.IsDir() {
			continue
		}
		result = append(result, File{Path: file.Path, Data: append([]byte(nil), file.Content...), Mode: uint32(file.Mode.Perm())})
	}
	return normalizeFiles(result)
}

func validationFromResult(result skillbundle.Result, compileErr error) Validation {
	validation := Validation{Valid: compileErr == nil && result.Report.Valid, Name: result.Metadata.Name, Description: result.Metadata.Description, Version: result.Metadata.Version, SHA256: result.SHA256, Size: int64(len(result.Archive)), Errors: []string{}, Warnings: []string{}}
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
