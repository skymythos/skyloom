package llmgateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func currentUser(ctx context.Context) (string, error) {
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || p.SubjectID == "" {
		return "", ErrForbidden
	}
	return p.SubjectID, nil
}
func requireAdmin(ctx context.Context) error {
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || !p.CanOperatePlatform() {
		return ErrForbidden
	}
	return nil
}
func requireMember(ctx context.Context) error {
	p, ok := identity.PrincipalFromContext(ctx)
	if !ok || p.SubjectID == "" {
		return ErrForbidden
	}
	return nil
}
func status(v encryptedCredential) CredentialStatus {
	updated := v.UpdatedAt
	return CredentialStatus{GatewayID: v.GatewayID, Configured: v.Configured, Revision: v.Revision, UpdatedAt: &updated}
}
func platformStatus(v encryptedPlatformCredential) PlatformCredentialStatus {
	updated := v.UpdatedAt
	return PlatformCredentialStatus{AuthMode: credentialAuthMode(v), HeaderKey: v.HeaderKey, GatewayID: v.GatewayID, Configured: v.Configured, Revision: v.Revision, UpdatedAt: &updated}
}
func workspaceStatus(v encryptedWorkspaceCredential) WorkspaceCredentialStatus {
	updated := v.UpdatedAt
	source := CredentialSourceUnknown
	if v.Configured {
		source = CredentialSourceWorkspace
	}
	return WorkspaceCredentialStatus{WorkspaceID: v.WorkspaceID, GatewayID: v.GatewayID, Configured: v.Configured, Source: source, Revision: v.Revision, UpdatedAt: &updated}
}
func validWorkspaceID(value string) bool {
	return value != "" && len(value) <= 128 && strings.TrimSpace(value) == value
}
func credentialAAD(userID, gatewayID string, revision uint64) []byte {
	return []byte(fmt.Sprintf("%s\x00%s\x00%d", userID, gatewayID, revision))
}
func platformCredentialAAD(gatewayID string, revision uint64) []byte {
	return []byte(fmt.Sprintf("platform\x00%s\x00%d", gatewayID, revision))
}
func workspaceCredentialAAD(workspaceID, gatewayID string, revision uint64) []byte {
	return []byte(fmt.Sprintf("workspace\x00%s\x00%s\x00%d", workspaceID, gatewayID, revision))
}
func seal(key, plaintext, aad []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, plaintext, aad)), nil
}
func open(key []byte, encoded string, aad []byte) ([]byte, error) {
	sealed, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(sealed) < aead.NonceSize() {
		return nil, ErrInvalid
	}
	return aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], aad)
}

// normalizeModelProtocols 以声明能力为权威；旧单协议仅用于兼容缺失集合的配置。
// 显式能力覆盖陈旧 Protocol，不按 Provider 猜能力，也不将旧协议追加回集合。
func normalizeModelProtocols(legacy runnerv1.ModelProtocol, supported []runnerv1.ModelProtocol) (runnerv1.ModelProtocol, []runnerv1.ModelProtocol, error) {
	if supported == nil {
		supported = []runnerv1.ModelProtocol{legacy}
	}
	capabilities := make([]runnerv1.ModelProtocol, 0, len(supported))
	seen := make(map[runnerv1.ModelProtocol]bool, len(supported))
	for _, protocol := range supported {
		if !protocol.Valid() {
			return "", nil, ErrInvalid
		}
		if !seen[protocol] {
			capabilities = append(capabilities, protocol)
			seen[protocol] = true
		}
	}
	protocol, ok := SelectAgentProtocol(capabilities)
	if !ok {
		return "", nil, ErrInvalid
	}
	return protocol, capabilities, nil
}

func validateModelInputModalities(inputs []string) error {
	_, err := normalizeInputModalities(inputs)
	return err
}

func normalizeInputModalities(inputs []string) ([]string, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	hasImage := false
	for _, raw := range inputs {
		switch raw {
		case "text":
		case "image":
			hasImage = true
		default:
			return nil, ErrInvalid
		}
	}
	if hasImage {
		return []string{"text", "image"}, nil
	}
	return []string{"text"}, nil
}

func validateBaseURL(v string) error {
	if strings.TrimSpace(v) != v || v == "" {
		return ErrInvalid
	}
	p, err := url.Parse(v)
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" || p.User != nil || p.RawQuery != "" || p.Fragment != "" {
		return ErrInvalid
	}
	return nil
}
func cloneModels(v map[string]Model) map[string]Model {
	c := make(map[string]Model, len(v))
	for k, m := range v {
		m.SupportedProtocols = slices.Clone(m.SupportedProtocols)
		m.InputModalities = slices.Clone(m.InputModalities)
		c[k] = m
	}
	return c
}
func cloneGateway(g Gateway) Gateway {
	if g.Enabled != nil {
		enabled := *g.Enabled
		g.Enabled = &enabled
	}
	g.Protocols = append([]runnerv1.ModelProtocol(nil), g.Protocols...)
	g.Models = cloneModels(g.Models)
	return g
}
func sortGateways(v []Gateway) {
	slices.SortFunc(v, func(a, b Gateway) int { return strings.Compare(a.ID, b.ID) })
}

func filterGateways(values []Gateway, kind GatewayKind) []Gateway {
	filtered := make([]Gateway, 0, len(values))
	for _, gateway := range values {
		if gateway.Kind == kind {
			filtered = append(filtered, gateway)
		}
	}
	return filtered
}
