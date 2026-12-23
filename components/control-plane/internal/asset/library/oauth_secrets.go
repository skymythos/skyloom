package assetlibrary

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const oauthCipherPrefix = "fusion-oauth:v1:"

var ErrSecretStorage = errors.New("marketplace OAuth secret storage unavailable")

// SecretCipher 使用控制面已有密钥提供者加密应用密钥；不能退回明文保存。
type SecretCipher interface {
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
	Version() string
}
type encryptedOAuthSecret struct {
	KeyVersion string `json:"keyVersion"`
	Ciphertext string `json:"ciphertext"`
}

// SetSecretCipher 仅在服务接收请求前调用，同时原位加密旧定义，保留版本、摘要及审计信息。
func (s *Service) SetSecretCipher(ctx context.Context, cipher SecretCipher) error {
	if err := s.ConfigureSecretCipher(cipher); err != nil {
		return err
	}
	repo := s.repository
	if builtin, ok := repo.(*builtinRepository); ok {
		repo = builtin.Repository
	}
	if migration, ok := repo.(interface {
		EncryptOAuthSecrets(context.Context, SecretCipher) error
	}); ok {
		return migration.EncryptOAuthSecrets(ctx, cipher)
	}
	return nil
}
func oauthAAD(assetID, name string) []byte {
	return []byte("marketplace-oauth\x00" + assetID + "\x00" + name + "\x00clientSecret")
}
func transformAssetSecrets(ctx context.Context, value Asset, cipher SecretCipher, seal bool) (Asset, error) {
	if value.Kind != KindMCP {
		return value, nil
	}
	value = value.clone()
	transform := func(name, secret string) (string, error) {
		return transformOAuthSecret(ctx, cipher, value.ID, name, secret, seal)
	}

	var err error
	if value.Draft != nil {
		value.Draft.Content, err = api.TransformOAuthSecrets(value.Draft.Content, transform)
		if err != nil {
			return Asset{}, err
		}
	}
	for i := range value.Releases {
		value.Releases[i].Content, err = api.TransformOAuthSecrets(value.Releases[i].Content, transform)
		if err != nil {
			return Asset{}, err
		}
	}
	if !seal {
		value.refreshDraftProjection()
	}
	return value, nil
}
func (s *Service) loadAsset(ctx context.Context, id string) (Asset, error) {
	value, err := s.repository.Get(ctx, id)
	if err != nil {
		return Asset{}, err
	}
	if !value.Scope.Valid() {
		return Asset{}, ErrNotFound
	}
	value.Releases = slices.DeleteFunc(slices.Clone(value.Releases), func(release Release) bool { return !release.Scope.Valid() })
	return transformAssetSecrets(ctx, value, s.secretCipher, false)
}
func (s *Service) createAsset(ctx context.Context, value Asset) (Asset, error) {
	sealed, err := transformAssetSecrets(ctx, value, s.secretCipher, true)
	if err != nil {
		return Asset{}, err
	}
	stored, err := s.repository.Create(ctx, sealed)
	if err != nil {
		return Asset{}, err
	}
	return transformAssetSecrets(ctx, stored, s.secretCipher, false)
}
func (s *Service) saveAsset(ctx context.Context, value Asset, revision uint64, action string) (Asset, error) {
	sealed, err := transformAssetSecrets(ctx, value, s.secretCipher, true)
	if err != nil {
		return Asset{}, err
	}
	stored, err := s.repository.Save(ctx, sealed, revision, action)
	if err != nil {
		return Asset{}, err
	}
	return transformAssetSecrets(ctx, stored, s.secretCipher, false)
}

// PublicAsset 隐去所有公共或维护响应中的密钥；修改密钥使用 keep/replace/clear 命令。
func PublicAsset(value Asset) Asset {
	if value.Kind != KindMCP {
		return value
	}
	value = value.clone()
	if value.Draft != nil {
		value.Draft.Content = api.RedactOAuthSecrets(value.Draft.Content)
	}
	for i := range value.Releases {
		value.Releases[i].Content = api.RedactOAuthSecrets(value.Releases[i].Content)
	}
	return value
}

func sealOAuthSecret(ctx context.Context, cipher SecretCipher, assetID, name, secret string) (string, error) {
	if cipher == nil {
		return "", ErrSecretStorage
	}
	wrapped, err := cipher.Wrap(ctx, []byte(secret), oauthAAD(assetID, name))
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(encryptedOAuthSecret{KeyVersion: cipher.Version(), Ciphertext: wrapped})
	return oauthCipherPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

func transformOAuthSecret(ctx context.Context, cipher SecretCipher, assetID, name, secret string, seal bool) (string, error) {
	if api.IsLegacyOAuthReference(secret) {
		return secret, nil
	}
	encrypted := strings.HasPrefix(secret, oauthCipherPrefix)
	if !seal && !encrypted {
		return secret, nil
	}
	if cipher == nil {
		return "", ErrSecretStorage
	}
	if seal {
		return sealOAuthSecret(ctx, cipher, assetID, name, secret)
	}

	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(secret, oauthCipherPrefix))
	if err != nil {
		return "", ErrSecretStorage
	}
	var wrapped encryptedOAuthSecret
	if json.Unmarshal(raw, &wrapped) != nil {
		return "", ErrSecretStorage
	}
	plain, err := cipher.Unwrap(ctx, wrapped.KeyVersion, wrapped.Ciphertext, oauthAAD(assetID, name))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// ConfigureSecretCipher 仅安装密钥，不执行迁移；一次性升级命令据此保留 skipMigrations 语义。
func (s *Service) ConfigureSecretCipher(cipher SecretCipher) error {
	if s == nil || cipher == nil {
		return ErrSecretStorage
	}
	s.secretCipher = cipher
	return nil
}
