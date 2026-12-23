package notificationconnection

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

// Save 创建或更新连接；每次保存生成新版本，同版本并发写只能有一个成功。
func (s Service) Save(ctx context.Context, p iam.Principal, q SaveRequest) (Connection, error) {
	c := q.Connection
	if !canManage(p, c) {
		return Connection{}, ErrForbidden
	}
	if s.Store == nil || s.Cipher == nil {
		return Connection{}, ErrUnavailable
	}
	if c.ID == "" && q.ExpectedRevision == 0 {
		c.ID = uuid.NewString()
	}
	normalize(&c)
	prior, err := s.priorForSave(ctx, p, c, q.ExpectedRevision)
	if err != nil {
		return Connection{}, err
	}
	credentials, err := s.credentialsForSave(ctx, c, q, prior)
	if err != nil {
		return Connection{}, err
	}
	c.URL = credentials.URL
	if !valid(c) || !validAuthentication(c, credentials.Secret) || !validMessage(c) {
		return Connection{}, ErrInvalid
	}
	if err = s.configureOAuth(ctx, p, &c); err != nil {
		return Connection{}, err
	}
	c.Revision, c.UpdatedBy, c.UpdatedAt = q.ExpectedRevision+1, p.SubjectID, time.Now().UTC()
	c.CreatedBy, c.CreatedAt = prior.CreatedBy, prior.CreatedAt
	if q.ExpectedRevision == 0 {
		c.CreatedBy, c.CreatedAt = p.SubjectID, c.UpdatedAt
	}
	c.SecretConfigured, c.URLConfigured = credentials.Secret != "", true
	c.URL = ""
	// URL 与秘密均不允许换行，沿用既有凭据的换行分隔编码后整体加密。
	ciphertext, err := s.Cipher.Wrap(ctx, []byte(credentials.URL+"\n"+credentials.Secret), aad(c))
	if err != nil {
		return Connection{}, ErrUnavailable
	}
	stored, err := s.Store.Save(ctx, Record{Connection: c, Ciphertext: ciphertext, KeyVersion: s.Cipher.Version()}, q.ExpectedRevision)
	return stored.Connection, err
}

func (s Service) credentialsForSave(ctx context.Context, c Connection, q SaveRequest, prior Record) (Credentials, error) {
	// 完整替换不依赖旧密钥，仍可修复已无法解密的旧凭据。
	if c.URL != "" && (q.Secret != nil || c.AuthType == "none" || c.AuthType == "oauth2") {
		return changedCredentials(Credentials{}, c, "", q.Secret), nil
	}
	credentials := Credentials{}
	var err error
	if prior.Ciphertext != "" {
		credentials, err = readCredentials(ctx, s.Cipher, prior)
		if err != nil {
			return Credentials{}, err
		}
	}
	normalize(&prior.Connection)
	return changedCredentials(credentials, c, prior.AuthType, q.Secret), nil
}

func changedCredentials(credentials Credentials, c Connection, priorAuth string, secret *string) Credentials {
	if c.URL != "" {
		credentials.URL = c.URL
	}
	if c.AuthType != priorAuth || c.AuthType == "none" || c.AuthType == "oauth2" {
		credentials.Secret = ""
	}
	if secret != nil {
		credentials.Secret = *secret
	}
	return credentials
}

func valid(c Connection) bool {
	if !validTarget(c.URL) || !validIdentity(c) || !validFields(c.AllowedFields) {
		return false
	}
	if c.Scope == "workspace" {
		return c.WorkspaceID != "" && !c.AllWorkspaces && len(c.AllowedWorkspaces) == 0
	}
	return c.Scope == "platform" && c.WorkspaceID == "" && validWorkspaceGrants(c)
}

func validTarget(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == "" && len(raw) <= 4096
}

func validIdentity(c Connection) bool {
	return c.ID != "" && len(c.ID) <= 100 && strings.TrimSpace(c.Name) != "" && len(c.Name) <= 200 && len(c.AllowedFields) > 0 && len(c.AllowedFields) <= 64
}

func validWorkspaceGrants(c Connection) bool {
	if len(c.AllowedWorkspaces) > 1000 || (c.AllWorkspaces && len(c.AllowedWorkspaces) > 0) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range c.AllowedWorkspaces {
		if id == "" || strings.TrimSpace(id) != id || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (s Service) priorForSave(ctx context.Context, p iam.Principal, c Connection, expected uint64) (Record, error) {
	if expected == 0 {
		return Record{}, nil
	}
	prior, err := s.Store.Get(ctx, c.ID, 0)
	if err != nil {
		return Record{}, err
	}
	if !canManage(p, prior.Connection) || prior.Scope != c.Scope || prior.WorkspaceID != c.WorkspaceID {
		return Record{}, ErrForbidden
	}
	if prior.Revision != expected {
		return Record{}, ErrConflict
	}
	return prior, nil
}

var fieldPath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)*$`)

func validFields(fields []string) bool {
	seen := map[string]bool{}
	for _, field := range fields {
		if len(field) > 200 || !fieldPath.MatchString(field) || seen[field] {
			return false
		}
		seen[field] = true
	}
	return true
}

func aad(c Connection) []byte {
	return []byte(fmt.Sprintf("notification:%s:%s:%s:%d", c.Scope, c.WorkspaceID, c.ID, c.Revision))
}

// List 返回调用方可以管理的连接；平台配置与工作区配置分开查询。
func (s Service) List(ctx context.Context, p iam.Principal, scope, workspace string) ([]Connection, error) {
	if !canManage(p, Connection{Scope: scope, WorkspaceID: workspace}) {
		return nil, ErrForbidden
	}
	if s.Store == nil {
		return nil, ErrUnavailable
	}
	records, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	result := []Connection{}
	for _, record := range records {
		if record.Scope == scope && record.WorkspaceID == workspace {
			result = append(result, publicConnection(record.Connection))
		}
	}
	return result, nil
}

// Usable 仅返回当前工作区获授权且启用的连接，不返回密钥和地址。
func (s Service) Usable(ctx context.Context, p iam.Principal, workspace string) ([]Option, error) {
	if p.SubjectID == "" || p.IsService() || !p.CanAccessWorkspace(workspace) {
		return nil, ErrForbidden
	}
	if s.Store == nil {
		return nil, ErrUnavailable
	}
	records, err := s.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	result := []Option{}
	for _, record := range records {
		if canUse(p, workspace, record.Connection) {
			result = append(result, Option{ID: record.ID, Name: record.Name, Scope: record.Scope, AllowedFields: record.AllowedFields, Revision: record.Revision})
		}
	}
	return result, nil
}

// Resolve 先按当前配置复核授权，再读取指定不可变版本；零版本表示读取当前版本。
func (s Service) Resolve(ctx context.Context, p iam.Principal, workspace, id string, revision uint64) (Connection, error) {
	if s.Store == nil {
		return Connection{}, ErrUnavailable
	}
	current, err := s.Store.Get(ctx, id, 0)
	if err != nil {
		return Connection{}, err
	}
	if !canUse(p, workspace, current.Connection) {
		return Connection{}, ErrForbidden
	}
	if revision == 0 || revision == current.Revision {
		return publicConnection(current.Connection), nil
	}
	frozen, err := s.Store.Get(ctx, id, revision)
	if err != nil {
		return Connection{}, err
	}
	if !canUse(p, workspace, frozen.Connection) {
		return Connection{}, ErrForbidden
	}
	return publicConnection(frozen.Connection), nil
}

// Credentials 只供投递器在当前授权通过后读取固定版本的地址与凭据，不进入管理响应。
func (s Service) Credentials(ctx context.Context, p iam.Principal, workspace, id string, revision uint64) (Credentials, error) {
	if _, err := s.Resolve(ctx, p, workspace, id, revision); err != nil {
		return Credentials{}, err
	}
	if s.Cipher == nil {
		return Credentials{}, ErrUnavailable
	}
	record, err := s.Store.Get(ctx, id, revision)
	if err != nil {
		return Credentials{}, err
	}
	return readCredentials(ctx, s.Cipher, record)
}

// AllowsExport 限制通知规则的源字段；允许字段的子路径也属于同一导出范围。
func AllowsExport(c Connection, fields map[string]string) bool {
	if len(fields) > 64 {
		return false
	}
	for name, source := range fields {
		if name == "" || len(name) > 100 || !allowedPath(c.AllowedFields, source) {
			return false
		}
	}
	return true
}

func allowedPath(allowed []string, path string) bool {
	for _, field := range allowed {
		if path == field || strings.HasPrefix(path, field+".") {
			return true
		}
	}
	return false
}

// ResolveExport 同时检查冻结版本和当前导出政策；收窄字段权限也作用于排队通知。
func (s Service) ResolveExport(ctx context.Context, p iam.Principal, workspace, id string, revision uint64, fields map[string]string) (Connection, error) {
	c, err := s.Resolve(ctx, p, workspace, id, revision)
	if err != nil {
		return Connection{}, err
	}
	if s.Store == nil {
		return Connection{}, ErrUnavailable
	}
	current, err := s.Store.Get(ctx, id, 0)
	if err != nil {
		return Connection{}, err
	}
	if !canUse(p, workspace, current.Connection) || !AllowsExport(c, fields) || !AllowsExport(current.Connection, fields) {
		return Connection{}, ErrForbidden
	}
	if err = s.checkOAuthDefinition(ctx, p, workspace, c); err != nil {
		return Connection{}, err
	}
	return c, nil
}
