package llmgateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const boundCredentialPrefix = "bound-v1."

// gatewayBinding 固定全部受信任端点。名称、模型额度和显示元数据不影响授权。
func gatewayBinding(gateway Gateway) string {
	endpoints := []string{string(gateway.Kind), strings.TrimRight(gateway.BaseURL, "/")}
	for _, model := range gateway.Models {
		if model.BaseURL != "" {
			endpoints = append(endpoints, strings.TrimRight(model.BaseURL, "/"))
		}
	}
	sort.Strings(endpoints)
	endpoints = uniqueEndpoints(endpoints)
	digest := sha256.Sum256([]byte(strings.Join(endpoints, "\x00")))
	return hex.EncodeToString(digest[:])
}

func uniqueEndpoints(values []string) []string {
	result := []string{}
	for _, value := range values {
		if len(result) == 0 || result[len(result)-1] != value {
			result = append(result, value)
		}
	}
	return result
}

func boundAAD(aad []byte, binding string) []byte {
	return append(append(append([]byte{}, aad...), 0), []byte(binding)...)
}

func bindingMatches(gateway Gateway, ciphertext string) bool {
	return strings.HasPrefix(ciphertext, boundCredentialPrefix+gatewayBinding(gateway)+".")
}

// encryptBound 将服务地址纳入密文及 DEK 的认证数据，旧密文无法被重新标记到新端点。
func (r *Registry) encryptBound(ctx context.Context, gatewayID, secret string, aad []byte) (string, string, error) {
	gateway, err := r.repository.GetGateway(ctx, gatewayID)
	if err != nil {
		return "", "", err
	}
	return r.encryptBoundGateway(ctx, gateway, secret, aad)
}

func (r *Registry) encryptBoundGateway(ctx context.Context, gateway Gateway, secret string, aad []byte) (string, string, error) {
	binding := gatewayBinding(gateway)
	aad = boundAAD(aad, binding)
	dek := make([]byte, 32)
	defer clear(dek)
	if _, err := rand.Read(dek); err != nil {
		return "", "", err
	}
	ciphertext, err := seal(dek, []byte(secret), aad)
	if err != nil {
		return "", "", err
	}
	wrapped, err := r.keys.Wrap(ctx, dek, aad)
	return boundCredentialPrefix + binding + "." + ciphertext, wrapped, err
}

// decryptBound 对未绑定的存量授权和地址变化都要求重新授权，保留原始密文和版本。
func (r *Registry) decryptBound(ctx context.Context, gatewayID, ciphertext, wrapped, keyVersion string, aad []byte) (string, error) {
	gateway, err := r.repository.GetGateway(ctx, gatewayID)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	return r.decryptBoundGateway(ctx, gateway, ciphertext, wrapped, keyVersion, aad)
}

// decryptBoundGateway 对捕获的端点快照验证绑定，防止并发换地址后把新凭据发送给旧地址。
func (r *Registry) decryptBoundGateway(ctx context.Context, gateway Gateway, ciphertext, wrapped, keyVersion string, aad []byte) (string, error) {
	if !bindingMatches(gateway, ciphertext) {
		return "", ErrSecretUnavailable
	}
	binding := gatewayBinding(gateway)
	aad = boundAAD(aad, binding)
	dek, err := r.keys.Unwrap(ctx, keyVersion, wrapped, aad)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	defer clear(dek)
	secret, err := open(dek, strings.TrimPrefix(ciphertext, boundCredentialPrefix+binding+"."), aad)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	defer clear(secret)
	return string(secret), nil
}

func requireWorkspaceAdmin(ctx context.Context, workspaceID string) error {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || !principal.CanManageWorkspace(strings.TrimSpace(workspaceID)) {
		return ErrForbidden
	}
	return nil
}
