package skillsync

import (
	"context"
	"errors"
	"regexp"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var ErrAuthorizationRequired = errors.New("skill source authorization required")

var syncRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

func (source Source) validateCredential() error {
	if source.CredentialSource == "" {
		return ErrAuthorizationRequired
	}
	if !source.credentialScopeAllowed() || !syncRefPattern.MatchString(source.Ref) {
		return ErrInvalid
	}
	return nil
}

func (source Source) credentialScopeAllowed() bool {
	switch source.CredentialSource {
	case gitconnector.CredentialAnonymous:
		return source.CredentialOwnerUserID == ""
	case gitconnector.CredentialUser:
		return source.Scope == ScopeWorkspace && source.CredentialOwnerUserID != ""
	case gitconnector.CredentialWorkspace:
		return source.Scope == ScopeWorkspace && source.CredentialOwnerUserID == ""
	default:
		return false
	}
}

func (source Source) readRequest() GitReadRequest {
	return GitReadRequest{SourceID: source.ID, SourceRevision: source.Revision, GitServiceID: source.GitServiceID, Repository: source.Repository, Ref: source.Ref,
		Credential: gitconnector.ReadOnlySyncRequest{Source: source.CredentialSource, UserID: source.CredentialOwnerUserID, WorkspaceID: source.WorkspaceID, ConnectorID: source.GitServiceID}}
}

func assignCredentialOwner(principal identity.Principal, source *Source) error {
	if source.CredentialSource == gitconnector.CredentialUser {
		source.CredentialOwnerUserID = principal.SubjectID
	}
	return source.validateCredential()
}

// authorizeRun 在取用与发布边界核对当前配置、授权和冻结版本，修改默认值不会替换本次版本。
func (c *Coordinator) authorizeRun(ctx context.Context, source Source, grant GitReadRequest) error {
	current, err := c.repository.GetSource(ctx, source.ID)
	if err != nil {
		return err
	}
	if current.Revision != source.Revision || current.Paused {
		return ErrRevision
	}
	return c.git.Authorize(ctx, grant)
}

func validatePublication(request PublishRequest) error {
	source := Source{Scope: request.Scope, WorkspaceID: request.WorkspaceID, OwnerUserID: request.OwnerUserID, CredentialSource: request.CredentialSource, CredentialOwnerUserID: request.CredentialOwnerUserID, Ref: request.Ref}
	if err := source.validateCredential(); err != nil {
		return err
	}
	if source.Scope != ScopePublic && source.Scope != ScopeWorkspace || request.CapabilityID != "" && !capabilityregistry.ValidCapabilityID(request.CapabilityID) {
		return ErrInvalid
	}
	if request.Authorize == nil {
		return ErrAuthorizationRequired
	}
	return nil
}
