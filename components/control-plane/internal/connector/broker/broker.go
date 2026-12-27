package connectorbroker

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

const defaultTokenTTL = 2 * time.Hour

type Config struct {
	Repository Repository
	Documents  Documents
	Access     Access
	TaskAccess TaskAccess
	TokenKey   []byte
	TokenTTL   time.Duration
	Now        func() time.Time
}

type Broker struct {
	repository Repository
	documents  Documents
	access     Access
	taskAccess TaskAccess
	tokenKey   []byte
	tokenTTL   time.Duration
	now        func() time.Time
}

type claims struct {
	Audience       string        `json:"aud"`
	TaskID         string        `json:"task"`
	UserID         string        `json:"sub"`
	OrganizationID string        `json:"org"`
	WorkspaceID    string        `json:"workspace"`
	Capabilities   []string      `json:"capabilities"`
	Sources        []claimSource `json:"sources"`
	ExpiresAt      int64         `json:"exp"`
	IssuedAt       int64         `json:"iat"`
	JTI            string        `json:"jti"`
}

type claimSource struct {
	Source Source `json:"source"`
	Grant  Grant  `json:"grant"`
}

func New(config Config) (*Broker, error) {
	if config.Repository == nil || config.Documents == nil || config.Access == nil || len(config.TokenKey) < 32 {
		return nil, ErrInvalid
	}
	if config.TokenTTL <= 0 {
		config.TokenTTL = defaultTokenTTL
	}
	if config.TokenTTL > 24*time.Hour {
		return nil, ErrInvalid
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Broker{repository: config.Repository, documents: config.Documents, access: config.Access, taskAccess: config.TaskAccess, tokenKey: append([]byte(nil), config.TokenKey...), tokenTTL: config.TokenTTL, now: config.Now}, nil
}

func (b *Broker) Delegate(ctx context.Context, request DelegateRequest) (Delegation, error) {
	request.TaskID = strings.TrimSpace(request.TaskID)
	request.UserID = strings.TrimSpace(request.UserID)
	request.OrganizationID = strings.TrimSpace(request.OrganizationID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if request.TaskID == "" || request.UserID == "" || request.OrganizationID == "" || request.WorkspaceID == "" || len(request.Sources) == 0 || len(request.Sources) > 32 {
		return Delegation{}, ErrInvalid
	}
	if err := b.access.AuthorizeConnectorTask(ctx, request.UserID, request.OrganizationID, request.WorkspaceID); err != nil {
		return Delegation{}, ErrForbidden
	}
	resolved := make([]claimSource, 0, len(request.Sources))
	publicSources := make([]Source, 0, len(request.Sources))
	seen := map[string]bool{}
	for _, source := range request.Sources {
		canonical, err := canonicalSource(source)
		if err != nil {
			return Delegation{}, ErrInvalid
		}
		if seen[canonical.ID] {
			continue
		}
		seen[canonical.ID] = true
		grant, err := b.documents.ResolveTaskGrant(ctx, ResolveGrantRequest{OrganizationID: request.OrganizationID, WorkspaceID: request.WorkspaceID, UserID: request.UserID, Provider: canonical.Provider})
		if err != nil || !sameGrantScope(grant, request.UserID, request.OrganizationID, request.WorkspaceID, canonical.Provider) {
			return Delegation{}, ErrForbidden
		}
		resolved = append(resolved, claimSource{Source: canonical, Grant: grant})
		publicSources = append(publicSources, canonical)
	}
	now := b.now().UTC()
	jti, err := randomID()
	if err != nil {
		return Delegation{}, err
	}
	value := claims{Audience: AudienceEnterpriseDocs, TaskID: request.TaskID, UserID: request.UserID, OrganizationID: request.OrganizationID, WorkspaceID: request.WorkspaceID, Capabilities: []string{CapabilityRead}, Sources: resolved, IssuedAt: now.Unix(), ExpiresAt: now.Add(b.tokenTTL).Unix(), JTI: jti}
	token, err := b.sign(value)
	return Delegation{Token: token, ExpiresAt: now.Add(b.tokenTTL), Sources: publicSources}, err
}

func (b *Broker) Read(ctx context.Context, token, sourceID string) (SourceSnapshot, error) {
	value, err := b.verify(token)
	if err != nil {
		return SourceSnapshot{}, err
	}
	if err = b.access.AuthorizeConnectorTask(ctx, value.UserID, value.OrganizationID, value.WorkspaceID); err != nil {
		return SourceSnapshot{}, ErrForbidden
	}
	if b.taskAccess != nil {
		if err = b.taskAccess.AuthorizeConnectorRead(ctx, value.TaskID, value.UserID, value.WorkspaceID); err != nil {
			return SourceSnapshot{}, ErrForbidden
		}
	}
	var selected *claimSource
	for index := range value.Sources {
		if value.Sources[index].Source.ID == sourceID {
			selected = &value.Sources[index]
			break
		}
	}
	if selected == nil || !sameGrantScope(selected.Grant, value.UserID, value.OrganizationID, value.WorkspaceID, selected.Source.Provider) {
		return SourceSnapshot{}, ErrForbidden
	}
	if err = b.documents.ValidateTaskGrant(ctx, selected.Grant); err != nil {
		return SourceSnapshot{}, ErrForbidden
	}
	if snapshot, getErr := b.repository.GetSnapshot(ctx, value.TaskID, sourceID); getErr == nil {
		return snapshot, nil
	} else if !errors.Is(getErr, ErrNotFound) {
		return SourceSnapshot{}, getErr
	}
	document, err := b.documents.FetchTaskDocument(ctx, FetchDocumentRequest{Grant: selected.Grant, URL: selected.Source.URL})
	if err != nil || strings.TrimSpace(document.Markdown) == "" || !strings.EqualFold(document.Provider, selected.Source.Provider) {
		if err != nil {
			return SourceSnapshot{}, err
		}
		return SourceSnapshot{}, ErrInvalid
	}
	digest := sha256.Sum256([]byte(document.Markdown))
	snapshot := SourceSnapshot{TaskID: value.TaskID, SourceID: sourceID, Provider: selected.Source.Provider, ConnectionID: selected.Grant.ConnectionID, GrantRevision: selected.Grant.Revision, ExternalDocumentID: document.ExternalDocumentID, CanonicalURL: document.CanonicalURL, ExternalRevision: document.ExternalRevision, Title: document.Title, Markdown: document.Markdown, SHA256: hex.EncodeToString(digest[:]), ActorID: value.UserID, FrozenAt: b.now().UTC(), Revision: 1}
	return b.repository.CreateSnapshot(ctx, snapshot)
}

func (b *Broker) List(ctx context.Context, token string) ([]Source, error) {
	value, err := b.verify(token)
	if err != nil {
		return nil, err
	}
	if err = b.access.AuthorizeConnectorTask(ctx, value.UserID, value.OrganizationID, value.WorkspaceID); err != nil {
		return nil, ErrForbidden
	}
	if b.taskAccess != nil {
		if err = b.taskAccess.AuthorizeConnectorRead(ctx, value.TaskID, value.UserID, value.WorkspaceID); err != nil {
			return nil, ErrForbidden
		}
	}
	result := make([]Source, 0, len(value.Sources))
	for _, source := range value.Sources {
		if err = b.documents.ValidateTaskGrant(ctx, source.Grant); err != nil {
			return nil, ErrForbidden
		}
		result = append(result, source.Source)
	}
	return result, nil
}

func (b *Broker) sign(value claims) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, b.tokenKey)
	_, _ = mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (b *Broker) verify(token string) (claims, error) {
	payloadText, signatureText, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || payloadText == "" || signatureText == "" {
		return claims{}, ErrUnauthorized
	}
	signature, err := base64.RawURLEncoding.DecodeString(signatureText)
	if err != nil {
		return claims{}, ErrUnauthorized
	}
	mac := hmac.New(sha256.New, b.tokenKey)
	_, _ = mac.Write([]byte(payloadText))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return claims{}, ErrUnauthorized
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadText)
	if err != nil {
		return claims{}, ErrUnauthorized
	}
	var value claims
	if json.Unmarshal(payload, &value) != nil || value.Audience != AudienceEnterpriseDocs || value.TaskID == "" || value.UserID == "" || value.OrganizationID == "" || value.WorkspaceID == "" || value.JTI == "" || !contains(value.Capabilities, CapabilityRead) || len(value.Sources) == 0 || !b.now().UTC().Before(time.Unix(value.ExpiresAt, 0)) {
		return claims{}, ErrUnauthorized
	}
	return value, nil
}

func canonicalSource(source Source) (Source, error) {
	source.Provider = strings.ToLower(strings.TrimSpace(source.Provider))
	source.URL = strings.TrimSpace(source.URL)
	if source.Provider != "lark" && source.Provider != "feishu" && source.Provider != "slack" && source.Provider != "dingtalk" && source.Provider != "wecom" {
		return Source{}, ErrInvalid
	}
	parsed, err := url.Parse(source.URL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return Source{}, ErrInvalid
	}
	parsed.Host = strings.ToLower(parsed.Host)
	source.URL = parsed.String()
	digest := sha256.Sum256([]byte(source.Provider + "\x00" + source.URL))
	source.ID = "source-" + hex.EncodeToString(digest[:12])
	return source, nil
}

func sameGrantScope(grant Grant, userID, organizationID, workspaceID, provider string) bool {
	return grant.ConnectionID != "" && grant.Revision > 0 && grant.OwnerUserID == userID && grant.OrganizationID == organizationID && grant.WorkspaceID == workspaceID && strings.EqualFold(grant.Provider, provider)
}

func randomID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func contains(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
