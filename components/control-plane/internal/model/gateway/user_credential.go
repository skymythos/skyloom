package llmgateway

import (
	"context"
	"fmt"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"strings"
)

// DefaultModelReference 返回平台目录的默认模型引用，不解析平台 Key。
// 它供个人执行选择默认模型使用；执行授权和个人密钥由调用方另行解析。
func (r *Registry) DefaultModelReference(ctx context.Context) (ModelRef, error) {
	if reference, found, err := r.workspaceDefault(ctx); found || err != nil {
		return reference, err
	}
	selection, err := r.repository.GetPlatformAgentModel(ctx)
	return ModelRef{GatewayID: selection.GatewayID, Model: selection.Model}, err
}

// ResolveUserCredential 解密已冻结的个人凭据，仅允许凭据所属用户访问。
// 例如 user-a 的版本 1 在轮换后仍返回版本 1；删除授权或版本不存在时返回
// ErrSecretUnavailable，不读取其他用户、工作区或平台密钥。
func (r *Registry) ResolveUserCredential(ctx context.Context, userID, gatewayID string, revision uint64) (string, error) {
	user, err := currentUser(ctx)
	if err != nil || user != userID {
		return "", ErrForbidden
	}
	if !idPattern.MatchString(gatewayID) || revision == 0 {
		return "", ErrInvalid
	}
	if IsPersonalProviderGateway(gatewayID) {
		if _, err := r.personalProviderUser(ctx); err != nil {
			return "", err
		}
		gateway, err := r.getPersonalProviderGateway(ctx, gatewayID)
		if err != nil {
			return "", ErrSecretUnavailable
		}
		credential, err := r.frozenUserCredential(ctx, userID, gatewayID, revision)
		if err != nil {
			return "", err
		}
		return r.decryptBoundGateway(ctx, gateway, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, credentialAAD(userID, gatewayID, revision))
	}
	if err := r.authorizePersonalCredentials(ctx, userID); err != nil {
		return "", err
	}
	credential, err := r.frozenUserCredential(ctx, userID, gatewayID, revision)
	if err != nil {
		return "", err
	}
	return r.decryptBound(ctx, gatewayID, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, credentialAAD(userID, gatewayID, revision))
}

// ResolveUserWorkspaceCredential 按冻结版本解密用户所在工作区的共享 LLM 凭据。
// 仅允许有效工作区成员在工作区未撤销该网关共享授权时读取，不降级或切换来源。
func (r *Registry) ResolveUserWorkspaceCredential(ctx context.Context, userID, workspaceID, gatewayID string, revision uint64) (string, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if err := validateUserWorkspaceCredentialAccess(ctx, userID, workspaceID, gatewayID, revision); err != nil {
		return "", err
	}
	if err := r.authorizePersonalCredentials(WithWorkspaceModelScope(ctx, workspaceID), userID); err != nil {
		return "", err
	}
	if err := r.authorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
		return "", err
	}
	return r.workspaceSecretAt(ctx, workspaceID, gatewayID, revision)
}

func validateUserWorkspaceCredentialAccess(ctx context.Context, userID, workspaceID, gatewayID string, revision uint64) error {
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID == "" || principal.SubjectID != userID || principal.IsService() || !principal.CanAccessWorkspace(workspaceID) {
		return ErrForbidden
	}
	if !validWorkspaceID(workspaceID) || !idPattern.MatchString(gatewayID) || IsPersonalProviderGateway(gatewayID) || revision == 0 {
		return ErrInvalid
	}
	return nil
}

func (r *Registry) frozenUserCredential(ctx context.Context, userID, gatewayID string, revision uint64) (encryptedCredential, error) {
	head, err := r.repository.GetCredential(ctx, userID, gatewayID)
	if err = unavailableUnlessConfigured(err, head.Configured); err != nil {
		return encryptedCredential{}, err
	}
	credential, err := r.repository.GetCredentialRevision(ctx, userID, gatewayID, revision)
	if err = unavailableUnlessConfigured(err, credential.Configured); err != nil {
		return encryptedCredential{}, err
	}
	return credential, nil
}

// GetCredentialRevision 读取一个个人密钥历史版本。是否仍获授权由 Registry 检查当前记录。
func (r *PostgresRepository) GetCredentialRevision(ctx context.Context, userID, gatewayID string, revision uint64) (encryptedCredential, error) {
	return scanCredential(r.query.QueryRow(ctx, "SELECT user_id,gateway_id,ciphertext,wrapped_dek,key_version,configured,revision,updated_at FROM user_llm_credential_revisions WHERE user_id=$1 AND gateway_id=$2 AND revision=$3 AND configured AND NOT EXISTS (SELECT 1 FROM user_llm_credential_revisions revoked WHERE revoked.user_id=$1 AND revoked.gateway_id=$2 AND revoked.revision>$3 AND NOT revoked.configured) AND EXISTS (SELECT 1 FROM user_llm_credentials current WHERE current.user_id=$1 AND current.gateway_id=$2 AND current.configured)", userID, gatewayID, revision))
}

// saveCredentialRevision 将 CAS 更新和历史版本写入放在同一 SQL 语句内。
// 更新失败时 changed 为空，不产生历史版本；成功时两项写入原子提交。
func saveCredentialRevision(update string) string {
	return "WITH changed AS (" + update + " RETURNING *), archived AS (" +
		"INSERT INTO user_llm_credential_revisions(user_id,gateway_id,revision,ciphertext,wrapped_dek,key_version,updated_at,configured) " +
		"SELECT user_id,gateway_id,revision,COALESCE(ciphertext,''),COALESCE(wrapped_dek,''),COALESCE(key_version,''),updated_at,configured FROM changed RETURNING user_id) " +
		"SELECT " + credentialColumns + " FROM changed"
}

func credentialRevisionKey(userID, gatewayID string, revision uint64) string {
	return fmt.Sprintf("%s\x00%d", credentialKey(userID, gatewayID), revision)
}

// GetCredentialRevision 从测试仓库读取个人凭据的冻结版本；不存在时返回 ErrNotFound。
func (r *FileRepository) GetCredentialRevision(ctx context.Context, userID, gatewayID string, revision uint64) (encryptedCredential, error) {
	if err := ctx.Err(); err != nil {
		return encryptedCredential{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, entry := range r.credentials {
		if entry.UserID == userID && entry.GatewayID == gatewayID && entry.Revision > revision && !entry.Configured {
			return encryptedCredential{}, ErrNotFound
		}
	}
	value, ok := r.credentials[credentialRevisionKey(userID, gatewayID, revision)]
	if !ok {
		return encryptedCredential{}, ErrNotFound
	}
	return value, nil
}
