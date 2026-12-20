package oidcprovider

import (
	"context"
	"errors"
	"slices"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type providerKey struct {
	*storage
	public bool
}

func (k providerKey) ID() string                                  { return digest(string(k.key.N.Bytes())) }
func (k providerKey) SignatureAlgorithm() jose.SignatureAlgorithm { return jose.RS256 }
func (k providerKey) Algorithm() jose.SignatureAlgorithm          { return jose.RS256 }
func (k providerKey) Use() string                                 { return "sig" }
func (k providerKey) Key() any {
	if k.public {
		return &k.key.PublicKey
	}
	return k.key
}
func (s *storage) SigningKey(context.Context) (op.SigningKey, error) {
	return providerKey{storage: s}, nil
}
func (s *storage) SignatureAlgorithms(context.Context) ([]jose.SignatureAlgorithm, error) {
	return []jose.SignatureAlgorithm{jose.RS256}, nil
}
func (s *storage) KeySet(context.Context) ([]op.Key, error) {
	return []op.Key{providerKey{storage: s, public: true}}, nil
}

func (s *storage) currentPrincipal(ctx context.Context, subject string) (identity.Principal, error) {
	principal, err := s.identities.ResolveActivePrincipal(ctx, subject)
	if err != nil || principal.IsService() {
		return identity.Principal{}, oidc.ErrAccessDenied().WithDescription("account unavailable")
	}
	return principal, nil
}

// fillUserInfo 重新查询当前账号角色，避免授权开始后撤权仍签发管理员声明。
func (s *storage) fillUserInfo(ctx context.Context, info *oidc.UserInfo, subject string, scopes []string) error {
	principal, err := s.currentPrincipal(ctx, subject)
	if err != nil {
		return err
	}
	info.Subject = principal.SubjectID
	if slices.Contains(scopes, "profile") {
		info.Name = principal.DisplayName
	}
	if slices.Contains(scopes, "email") {
		info.Email = principal.Email
	}
	role := "member"
	if principal.PlatformRole == identity.PlatformRoleAdmin {
		role = "admin"
	}
	info.AppendClaims("platform_role", role)
	return nil
}

func (s *storage) SetUserinfoFromRequest(ctx context.Context, info *oidc.UserInfo, request op.IDTokenRequest, scopes []string) error {
	return s.fillUserInfo(ctx, info, request.GetSubject(), scopes)
}
func (s *storage) SetUserinfoFromScopes(context.Context, *oidc.UserInfo, string, string, []string) error {
	return nil
}
func (s *storage) SetUserinfoFromToken(ctx context.Context, info *oidc.UserInfo, id, subject, origin string) error {
	var scopes []string
	if err := s.pool.QueryRow(ctx, `SELECT scopes FROM oidc_provider_tokens WHERE id=$1 AND issuer=$2 AND subject=$3 AND expires_at>now()`, id, s.config.Issuer, subject).Scan(&scopes); err != nil {
		return errors.New("invalid OIDC access token")
	}
	return s.fillUserInfo(ctx, info, subject, scopes)
}
func (s *storage) SetIntrospectionFromToken(context.Context, *oidc.IntrospectionResponse, string, string, string) error {
	return oidc.ErrRequestNotSupported()
}
func (s *storage) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return nil, nil
}
