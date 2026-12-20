package customconnector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

func normalizeConnector(value Connector) Connector {
	value.ID, value.WorkspaceID, value.Name = strings.TrimSpace(value.ID), strings.TrimSpace(value.WorkspaceID), strings.TrimSpace(value.Name)
	value.Description, value.EnvironmentName = strings.TrimSpace(value.Description), strings.TrimSpace(value.EnvironmentName)
	value.AuthorizationURL, value.TokenURL, value.ClientID = strings.TrimSpace(value.AuthorizationURL), strings.TrimSpace(value.TokenURL), strings.TrimSpace(value.ClientID)
	value.Scopes = normalizeScopes(value.Scopes)
	value.NotificationOrigins = append([]string{}, value.NotificationOrigins...)
	for i := range value.NotificationOrigins {
		value.NotificationOrigins[i] = strings.TrimSpace(value.NotificationOrigins[i])
	}
	return value
}

func validateConnector(value Connector) error {
	if !validConnectorMetadata(value) || !validConnectorClient(value) {
		return ErrInvalid
	}
	if !safeOAuthURL(value.AuthorizationURL, true) || !safeOAuthURL(value.TokenURL, false) {
		return ErrInvalid
	}
	if !validNotificationOrigins(value.NotificationOrigins) {
		return ErrInvalid
	}
	return nil
}

func validConnectorMetadata(value Connector) bool {
	if !idPattern.MatchString(value.ID) || value.WorkspaceID == "" || value.Name == "" || len(value.Name) > 128 || len(value.Description) > 2048 {
		return false
	}
	return environmentPattern.MatchString(value.EnvironmentName) && !reservedEnvironment(value.EnvironmentName)
}

func validConnectorClient(value Connector) bool {
	if value.ClientID == "" || len(value.ClientID) > 1024 || strings.ContainsAny(value.ClientID, "\x00\r\n") {
		return false
	}
	return len(value.Scopes) > 0 && len(value.Scopes) <= 64
}

func safeHTTPSURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && parsed.Fragment == ""
}

func safeOAuthURL(value string, allowQuery bool) bool {
	if !safeHTTPSURL(value) {
		return false
	}
	parsed, _ := url.Parse(value)
	if !allowQuery && parsed.RawQuery != "" {
		return false
	}
	for key := range parsed.Query() {
		normalized := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
		if strings.Contains(normalized, "secret") || strings.Contains(normalized, "token") || strings.Contains(normalized, "password") {
			return false
		}
	}
	return true
}

func safeReturnTo(value string) bool {
	if value == "" {
		return true
	}
	parsed, err := url.Parse(value)
	return err == nil && strings.HasPrefix(parsed.Path, "/") && !strings.HasPrefix(parsed.Path, "//") && parsed.Scheme == "" && parsed.Host == ""
}

func reservedEnvironment(value string) bool {
	return strings.HasPrefix(value, "FUSION_") || strings.HasPrefix(value, "OTEL_") || strings.HasPrefix(value, "KUBERNETES_") || value == "PATH" || value == "HOME"
}

func authorizationURL(connector Connector, state, verifier, callback string) (string, error) {
	parsed, err := url.Parse(connector.AuthorizationURL)
	if err != nil {
		return "", ErrInvalid
	}
	query := parsed.Query()
	query.Set("response_type", "code")
	query.Set("client_id", connector.ClientID)
	query.Set("redirect_uri", callback)
	query.Set("scope", strings.Join(connector.Scopes, " "))
	query.Set("state", state)
	digest := sha256.Sum256([]byte(verifier))
	query.Set("code_challenge", base64.RawURLEncoding.EncodeToString(digest[:]))
	query.Set("code_challenge_method", "S256")
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func (s *service) callbackURL(ctx context.Context) (string, error) {
	base := s.publicBaseURL
	if s.resolvePublicBaseURL != nil {
		var err error
		base, err = s.resolvePublicBaseURL(ctx)
		if err != nil {
			return "", err
		}
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return "", nil
	}
	if !validPublicBaseURL(base) {
		return "", ErrInvalid
	}
	return base + "/auth/custom-connectors/callback", nil
}

func connectorAAD(workspaceID, connectorID string) []byte {
	return []byte("customconnector:client\x00" + workspaceID + "\x00" + connectorID)
}

func authorizationAAD(id string) []byte { return []byte("customconnector:oauth\x00" + id) }

func credentialAAD(userID, workspaceID, connectorID string, revision uint64) []byte {
	return []byte(fmt.Sprintf("customconnector:credential\x00%s\x00%s\x00%s\x00%d", userID, workspaceID, connectorID, revision))
}

func randomText(size int) (string, error) {
	value := make([]byte, size)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func normalizeScopes(values []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && len(value) <= 256 && !strings.ContainsAny(value, "\r\n\t ") && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Strings(result)
	return result
}

func cloneStrings(values []string) []string { return append([]string{}, values...) }

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneStatus(value AuthorizationStatus) AuthorizationStatus {
	value.GrantedScopes = cloneStrings(value.GrantedScopes)
	value.ExpiresAt, value.UpdatedAt = cloneTime(value.ExpiresAt), cloneTime(value.UpdatedAt)
	return value
}

func publicConnector(record connectorRecord, callback string) Connector {
	value := record.Connector
	value.Scopes = cloneStrings(value.Scopes)
	value.NotificationOrigins = cloneStrings(value.NotificationOrigins)
	value.SecretConfigured = record.Secret.Ciphertext != "" && record.Secret.KeyVersion != ""
	value.CallbackURL = callback
	return value
}
