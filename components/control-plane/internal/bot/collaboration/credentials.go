package collaboration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func listCredentialStatuses(ctx context.Context, s *Service, principal identity.Principal, workspaceID, assetID string) ([]CredentialStatus, error) {
	workspaceID, assetID = strings.TrimSpace(workspaceID), strings.TrimSpace(assetID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	if assetID == "" {
		return nil, ErrInvalid
	}
	records, err := s.repository.ListCredentials(ctx, principal.SubjectID, workspaceID, assetID)
	if err != nil {
		return nil, err
	}
	values := make([]CredentialStatus, 0, len(records))
	for _, record := range records {
		values = append(values, record.CredentialStatus)
	}
	return values, nil
}

func saveCredential(ctx context.Context, s *Service, principal identity.Principal, request SaveCredentialRequest) (CredentialStatus, error) {
	request, err := normalizeSaveCredentialRequest(principal, s.cipher == nil, request)
	if err != nil {
		return CredentialStatus{}, err
	}
	if err := validateCredentialDefinition(ctx, s, principal, request); err != nil {
		return CredentialStatus{}, err
	}
	ciphertext, version, err := resolveSavedCredentialEnvelope(ctx, s, principal, request)
	if err != nil {
		return CredentialStatus{}, err
	}
	updated := s.now().UTC()
	record, err := s.repository.SaveCredential(ctx, credentialRecord{CredentialStatus: CredentialStatus{WorkspaceID: request.WorkspaceID, UserID: principal.SubjectID, AgentAssetID: request.AgentAssetID, Scheme: request.Scheme, Kind: request.Kind, HeaderName: request.HeaderName, Configured: true, UpdatedAt: updated}, Ciphertext: ciphertext, KeyVersion: version}, request.ExpectedRevision)
	if err != nil {
		return CredentialStatus{}, err
	}
	return record.CredentialStatus, nil
}

func normalizeSaveCredentialRequest(principal identity.Principal, missingCipher bool, request SaveCredentialRequest) (SaveCredentialRequest, error) {
	request.WorkspaceID, request.AgentAssetID, request.Scheme = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.AgentAssetID), strings.TrimSpace(request.Scheme)
	request.HeaderName = http.CanonicalHeaderKey(strings.TrimSpace(request.HeaderName))
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return SaveCredentialRequest{}, ErrForbidden
	}
	if missingCipher || request.AgentAssetID == "" || request.Scheme == "" || len(request.Scheme) > 128 || request.ExpectedRevision > 0 && request.Secret != nil && strings.TrimSpace(*request.Secret) == "" {
		return SaveCredentialRequest{}, ErrInvalid
	}
	return request, nil
}

func validateCredentialDefinition(ctx context.Context, s *Service, principal identity.Principal, request SaveCredentialRequest) error {
	asset, err := s.marketplace.Get(ctx, principal, request.AgentAssetID)
	if err != nil {
		if errors.Is(err, assetlibrary.ErrForbidden) {
			return ErrForbidden
		}
		return ErrAgentUnavailable
	}
	if asset.Status != assetlibrary.StatusActive {
		return ErrAgentUnavailable
	}
	lock, err := s.lockAgentRelease(ctx, principal, request.WorkspaceID, asset, "")
	if err != nil {
		return err
	}
	definition, exists := lock.SecurityDefinitions[request.Scheme]
	if !exists || !credentialMatchesDefinition(request.Kind, request.HeaderName, definition) {
		return ErrInvalid
	}
	return nil
}

func resolveSavedCredentialEnvelope(ctx context.Context, s *Service, principal identity.Principal, request SaveCredentialRequest) (string, string, error) {
	var current credentialRecord
	if request.ExpectedRevision > 0 {
		var err error
		current, err = s.repository.GetCredential(ctx, principal.SubjectID, request.WorkspaceID, request.AgentAssetID, request.Scheme)
		if err != nil {
			return "", "", err
		}
	}
	secret := ""
	if request.Secret != nil {
		secret = strings.TrimSpace(*request.Secret)
	}
	if request.ExpectedRevision == 0 && secret == "" || len(secret) > 64<<10 || strings.ContainsAny(secret, "\x00\r\n") {
		return "", "", ErrInvalid
	}
	if secret == "" {
		return current.Ciphertext, current.KeyVersion, nil
	}
	ciphertext, err := s.cipher.Wrap(ctx, []byte(secret), credentialAAD(principal.SubjectID, request.WorkspaceID, request.AgentAssetID, request.Scheme))
	if err != nil {
		return "", "", ErrForbidden
	}
	return ciphertext, s.cipher.Version(), nil
}

func deleteCredential(ctx context.Context, s *Service, principal identity.Principal, request DeleteCredentialRequest) error {
	request.WorkspaceID, request.AgentAssetID, request.Scheme = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.AgentAssetID), strings.TrimSpace(request.Scheme)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ErrForbidden
	}
	if request.AgentAssetID == "" || request.Scheme == "" || request.ExpectedRevision == 0 {
		return ErrInvalid
	}
	return s.repository.DeleteCredential(ctx, principal.SubjectID, request.WorkspaceID, request.AgentAssetID, request.Scheme, request.ExpectedRevision)
}

func resolveCredential(ctx context.Context, s *Service, principal identity.Principal, lock AgentLock) (ResolvedCredential, error) {
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(lock.WorkspaceID) {
		return ResolvedCredential{}, ErrForbidden
	}
	if len(lock.SecurityRequirements) == 0 {
		return ResolvedCredential{}, nil
	}
	if s.cipher == nil {
		return ResolvedCredential{}, ErrForbidden
	}
	records, err := s.repository.ListCredentials(ctx, principal.SubjectID, lock.WorkspaceID, lock.AssetID)
	if err != nil {
		return ResolvedCredential{}, err
	}
	byScheme := map[string]credentialRecord{}
	for _, record := range records {
		byScheme[record.Scheme] = record
	}
	for _, raw := range lock.SecurityRequirements {
		requirement, ok := securityRequirementSchemes(raw)
		if !ok {
			continue
		}
		if resolved, matched := resolveRequirementCredential(ctx, s, principal.SubjectID, lock, byScheme, requirement); matched {
			return resolved, nil
		}
	}
	return ResolvedCredential{}, ErrForbidden
}

func resolveRequirementCredential(ctx context.Context, s *Service, subjectID string, lock AgentLock, byScheme map[string]credentialRecord, requirement map[string]json.RawMessage) (ResolvedCredential, bool) {
	if len(requirement) == 0 {
		return ResolvedCredential{}, true
	}
	resolved := ResolvedCredential{Headers: map[string]string{}}
	for scheme := range requirement {
		record, ok := byScheme[scheme]
		if !ok {
			return ResolvedCredential{}, false
		}
		plain, err := s.cipher.Unwrap(ctx, record.KeyVersion, record.Ciphertext, credentialAAD(subjectID, lock.WorkspaceID, lock.AssetID, scheme))
		if err != nil {
			return ResolvedCredential{}, false
		}
		value := string(plain)
		clear(plain)
		if !applyResolvedCredentialValue(&resolved, record, value) {
			return ResolvedCredential{}, false
		}
	}
	return resolved, true
}

func applyResolvedCredentialValue(resolved *ResolvedCredential, record credentialRecord, value string) bool {
	if record.Kind == CredentialBearer && resolved.Authorization == "" {
		resolved.Authorization = "Bearer " + value
		return true
	}
	if record.Kind == CredentialAPIKey && safeCredentialHeader(record.HeaderName) {
		if _, duplicate := resolved.Headers[record.HeaderName]; duplicate {
			return false
		}
		resolved.Headers[record.HeaderName] = value
		return true
	}
	return false
}

type decodedSecurityDefinition struct {
	Type   string `json:"type"`
	Scheme string `json:"scheme"`
	In     string `json:"in"`
	Name   string `json:"name"`
}

var securityEnvelopeTypes = map[string]string{
	"apiKeySecurityScheme":        "apiKey",
	"httpAuthSecurityScheme":      "http",
	"oauth2SecurityScheme":        "oauth2",
	"openIdConnectSecurityScheme": "openIdConnect",
}

func credentialMatchesDefinition(kind CredentialKind, header string, raw json.RawMessage) bool {
	var definition decodedSecurityDefinition
	if json.Unmarshal(raw, &definition) != nil {
		return false
	}
	applyEnvelopeSecurityType(raw, &definition)
	if kind == CredentialBearer {
		return header == "" && bearerSecurityDefinition(definition)
	}
	if kind == CredentialAPIKey {
		return definition.Type == "apiKey" && definition.In == "header" && safeCredentialHeader(header) && http.CanonicalHeaderKey(definition.Name) == header
	}
	return false
}

func bearerSecurityDefinition(definition decodedSecurityDefinition) bool {
	return definition.Type == "oauth2" || definition.Type == "openIdConnect" || (definition.Type == "http" && strings.EqualFold(definition.Scheme, "bearer"))
}

func applyEnvelopeSecurityType(raw json.RawMessage, definition *decodedSecurityDefinition) {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) != nil {
		return
	}
	for name, value := range envelope {
		kind, ok := securityEnvelopeTypes[name]
		if !ok {
			continue
		}
		definition.Type = kind
		_ = json.Unmarshal(value, definition)
		return
	}
}

func securityRequirementSchemes(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return nil, false
	}
	if nested, exists := object["schemes"]; exists {
		var schemes map[string]json.RawMessage
		if json.Unmarshal(nested, &schemes) != nil {
			return nil, false
		}
		return schemes, true
	}
	return object, true
}

func safeCredentialHeader(value string) bool {
	value = http.CanonicalHeaderKey(strings.TrimSpace(value))
	if value == "" || strings.ContainsAny(value, "\r\n") {
		return false
	}
	switch strings.ToLower(value) {
	case "authorization", "host", "content-length", "content-type", "accept", "a2a-version":
		return false
	}
	return true
}

func credentialAAD(userID, workspaceID, assetID, scheme string) []byte {
	return []byte(fmt.Sprintf("roleagent:credential\x00%s\x00%s\x00%s\x00%s", userID, workspaceID, assetID, scheme))
}
