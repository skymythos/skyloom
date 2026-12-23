package githubwiki

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// Prepare 解析当前个人授权并冻结两种版本；不将 token 放入返回值。
// 例如 alice 的 connector revision=2、credential revision=4 → 返回同一请求及 2/4。
// 工作区/匿名凭据、非 GitHub Connector 或指定版本已变化时返回错误，不回退授权。
func (r *Reader) Prepare(ctx context.Context, request Request) (Request, error) {
	credential, err := r.resolve(ctx, request, false)
	if err != nil {
		return Request{}, err
	}
	request.Credential.ConnectorRevision = credential.Connector.Revision
	request.Credential.CredentialRevision = credential.CredentialRevision
	return request, nil
}

// Authorize 对照当前授权重验已冻结请求，供调用方在每次知识写入前调用。
// token 从版本 4 换成版本 5 或 Connector 更新 → ErrRevisionConflict，不使用历史 token。
func (r *Reader) Authorize(ctx context.Context, request Request) error {
	_, err := r.resolve(ctx, request, true)
	return err
}

func (r *Reader) resolve(ctx context.Context, request Request, frozen bool) (gitconnector.ResolvedSyncCredential, error) {
	if err := validateRequest(request, frozen); err != nil {
		return gitconnector.ResolvedSyncCredential{}, err
	}
	if err := ctx.Err(); err != nil {
		return gitconnector.ResolvedSyncCredential{}, err
	}
	// Registry 支持读取仍有效的历史凭据；这里必须读取当前版本后比较，才能感知账号切换。
	current := request.Credential
	current.ConnectorRevision, current.CredentialRevision = 0, 0
	credential, err := r.credentials.ResolveReadOnlySync(ctx, current)
	if err != nil {
		return gitconnector.ResolvedSyncCredential{}, fmt.Errorf("authorize Wiki: %w", err)
	}
	if credential.Connector.Provider != gitconnector.ProviderGitHub || credential.Connector.ID != current.ConnectorID {
		return gitconnector.ResolvedSyncCredential{}, ErrInvalid
	}
	if !validResolvedCredential(credential) {
		return gitconnector.ResolvedSyncCredential{}, gitconnector.ErrSecretUnavailable
	}
	if authorizationChanged(request, credential) {
		return gitconnector.ResolvedSyncCredential{}, gitconnector.ErrRevisionConflict
	}
	return credential, nil
}

func validResolvedCredential(credential gitconnector.ResolvedSyncCredential) bool {
	return credential.Connector.Enabled && credential.Connector.Revision > 0 && credential.CredentialRevision > 0 && credential.Secret != "" && len(credential.Secret) <= 4096 && !strings.ContainsAny(credential.Secret, "\x00\r\n")
}

func authorizationChanged(request Request, credential gitconnector.ResolvedSyncCredential) bool {
	return request.Credential.ConnectorRevision != 0 && request.Credential.ConnectorRevision != credential.Connector.Revision || request.Credential.CredentialRevision != 0 && request.Credential.CredentialRevision != credential.CredentialRevision
}

func validateRequest(request Request, frozen bool) error {
	credential := request.Credential
	if !validPersonalCredential(credential) || len(request.Repository) > 512 || !repositoryPattern.MatchString(request.Repository) {
		return ErrInvalid
	}
	for segment := range strings.SplitSeq(request.Repository, "/") {
		if segment == "." || segment == ".." {
			return ErrInvalid
		}
	}
	if frozen && (credential.ConnectorRevision == 0 || credential.CredentialRevision == 0) {
		return ErrInvalid
	}
	return nil
}

func validPersonalCredential(credential gitconnector.ReadOnlySyncRequest) bool {
	return credential.Source == gitconnector.CredentialUser && strings.TrimSpace(credential.UserID) != "" && strings.TrimSpace(credential.WorkspaceID) != "" && strings.TrimSpace(credential.ConnectorID) != ""
}
