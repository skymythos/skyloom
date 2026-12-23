package openapikey

import (
	"context"
	"fmt"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func validateCreateInput(principal iam.Principal, input CreateInput) (string, string, error) {
	ws := strings.TrimSpace(input.WorkspaceID)
	name := strings.TrimSpace(input.Name)
	if ws == "" || name == "" || len([]rune(name)) > 100 || len([]rune(input.Description)) > 500 {
		return "", "", ErrInvalid
	}
	if !principal.CanManageWorkspace(ws) {
		return "", "", ErrForbidden
	}
	return ws, name, nil
}

func prepareNewSecret(now time.Time, days *int, until *time.Time, rawGrants []Grant) (time.Time, []Grant, string, string, string, []byte, error) {
	expiresAt, err := ResolveExpiry(now, days, until)
	if err != nil {
		return time.Time{}, nil, "", "", "", nil, err
	}
	grants, err := NormalizeGrants(rawGrants)
	if err != nil {
		return time.Time{}, nil, "", "", "", nil, err
	}
	keyID, err := GenerateKeyID()
	if err != nil {
		return time.Time{}, nil, "", "", "", nil, err
	}
	token, displayPrefix, hash, err := GenerateSecretMaterial(keyID)
	if err != nil {
		return time.Time{}, nil, "", "", "", nil, err
	}
	return expiresAt, grants, keyID, token, displayPrefix, hash, nil
}

// Create 校验工作区管理员权限、有效期与授权范围后签发新密钥，并在响应中一次性返回明文。
func (s Service) Create(ctx context.Context, principal iam.Principal, input CreateInput) (CreatedKey, error) {
	ws, name, err := validateCreateInput(principal, input)
	if err != nil {
		return CreatedKey{}, err
	}
	now := s.now()
	expiresAt, grants, keyID, token, displayPrefix, hash, err := prepareNewSecret(now, input.ExpiresInDays, input.ExpiresAt, input.Grants)
	if err != nil {
		return CreatedKey{}, err
	}
	record := CreateRecordInput{
		Key: Key{
			ID: keyID, WorkspaceID: ws, Name: name, Description: strings.TrimSpace(input.Description),
			DisplayPrefix: displayPrefix, HashScheme: HashSchemeFokV1, Revision: 1,
			CreatedBy: principal.SubjectID, CreatedAt: now, ExpiresAt: expiresAt, Grants: grants,
		},
		SecretHash: hash,
		Event: Event{
			KeyID: keyID, WorkspaceID: ws, Revision: 1, Action: ActionCreated, ActorID: principal.SubjectID,
			Summary: fmt.Sprintf("创建 OpenAPI Key，授权 %d 项 Scope（有效期至 %s）", len(grants), expiresAt.Format("2006-01-02")), CreatedAt: now,
		},
	}
	return s.persistCreatedKey(ctx, principal, ws, record, token)
}

func (s Service) persistCreatedKey(ctx context.Context, principal iam.Principal, ws string, record CreateRecordInput, token string) (CreatedKey, error) {
	created, err := s.Store.Create(ctx, record)
	if err != nil {
		return CreatedKey{}, err
	}
	hydrated, err := s.hydrateKeys(ctx, principal, ws, []Key{created})
	if err != nil {
		return CreatedKey{}, err
	}
	return CreatedKey{Key: hydrated[0], Token: token}, nil
}

// Get 查询单把 OpenAPI Key 的完整元数据与绑定资源存续状态（限工作区管理员）。
func (s Service) Get(ctx context.Context, principal iam.Principal, workspaceID, keyID string) (Key, error) {
	ws, kid := strings.TrimSpace(workspaceID), strings.TrimSpace(keyID)
	if ws == "" || kid == "" {
		return Key{}, ErrInvalid
	}
	if !principal.CanManageWorkspace(ws) {
		return Key{}, ErrForbidden
	}
	key, err := s.Store.Get(ctx, ws, kid)
	if err != nil {
		return Key{}, err
	}
	hydrated, err := s.hydrateKeys(ctx, principal, ws, []Key{key})
	if err != nil {
		return Key{}, err
	}
	return hydrated[0], nil
}

// List 查询工作区 OpenAPI Key 列表；若同时传入 resourceType 与 resourceId 则允许普通工作区成员只读查看关联摘要。
func (s Service) List(ctx context.Context, principal iam.Principal, workspaceID string, filter ListFilter) ([]Key, error) {
	ws := strings.TrimSpace(workspaceID)
	if ws == "" {
		return nil, ErrInvalid
	}
	resourceScoped := filter.ResourceType != "" && strings.TrimSpace(filter.ResourceID) != ""
	if resourceScoped {
		if !principal.CanAccessWorkspace(ws) {
			return nil, ErrForbidden
		}
	} else if !principal.CanManageWorkspace(ws) {
		return nil, ErrForbidden
	}
	keys, err := s.Store.ListWorkspace(ctx, ws)
	if err != nil {
		return nil, err
	}
	hydrated, err := s.hydrateKeys(ctx, principal, ws, keys)
	if err != nil {
		return nil, err
	}
	return filterKeys(hydrated, filter, resourceScoped), nil
}

// ListEvents 查询单把 OpenAPI Key 的生命周期审计变更事件。
func (s Service) ListEvents(ctx context.Context, principal iam.Principal, workspaceID, keyID string, limit int) ([]Event, error) {
	ws, kid := strings.TrimSpace(workspaceID), strings.TrimSpace(keyID)
	if ws == "" || kid == "" {
		return nil, ErrInvalid
	}
	if !principal.CanManageWorkspace(ws) {
		return nil, ErrForbidden
	}
	events, err := s.Store.ListEvents(ctx, ws, kid, limit)
	if err != nil {
		return nil, err
	}
	nameCache := make(map[string]string)
	for i := range events {
		nameCache, events[i].ActorName = s.resolveUserName(ctx, nameCache, principal, events[i].ActorID)
	}
	return events, nil
}

func validateWorkspaceKeyMutation(principal iam.Principal, ws, kid string, expectedRevision int64) (string, string, error) {
	w, k := strings.TrimSpace(ws), strings.TrimSpace(kid)
	if w == "" || k == "" || expectedRevision < 1 {
		return "", "", ErrInvalid
	}
	if !principal.CanManageWorkspace(w) {
		return "", "", ErrForbidden
	}
	return w, k, nil
}

func (s Service) hydrateSingleKey(ctx context.Context, principal iam.Principal, ws string, key Key) (Key, error) {
	hydrated, err := s.hydrateKeys(ctx, principal, ws, []Key{key})
	if err != nil {
		return Key{}, err
	}
	return hydrated[0], nil
}

// Update 使用 expectedRevision CAS 更新密钥名称、用途说明和 Scope 授权范围（不更换秘密明文）。
func (s Service) Update(ctx context.Context, principal iam.Principal, input UpdateInput) (Key, error) {
	ws, kid, err := validateWorkspaceKeyMutation(principal, input.WorkspaceID, input.KeyID, input.ExpectedRevision)
	if err != nil {
		return Key{}, err
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len([]rune(name)) > 100 || len([]rune(input.Description)) > 500 {
		return Key{}, ErrInvalid
	}
	grants, err := NormalizeGrants(input.Grants)
	if err != nil {
		return Key{}, err
	}
	now := s.now()
	updated, err := s.Store.Update(ctx, UpdateRecordInput{
		WorkspaceID: ws, KeyID: kid, ExpectedRevision: input.ExpectedRevision,
		Name: name, Description: strings.TrimSpace(input.Description), Grants: grants,
		Event: Event{
			KeyID: kid, WorkspaceID: ws, Action: ActionUpdated, ActorID: principal.SubjectID,
			Summary: fmt.Sprintf("更新密钥名称/说明与 %d 项 Scope 授权范围", len(grants)), CreatedAt: now,
		},
	})
	if err != nil {
		return Key{}, err
	}
	return s.hydrateSingleKey(ctx, principal, ws, updated)
}

// Renew 原位延长密钥有效期（支持有效、即将过期和自然到期密钥，禁止已吊销密钥，不更换明文）。
func (s Service) Renew(ctx context.Context, principal iam.Principal, input RenewInput) (Key, error) {
	ws, kid, err := validateWorkspaceKeyMutation(principal, input.WorkspaceID, input.KeyID, input.ExpectedRevision)
	if err != nil {
		return Key{}, err
	}
	now := s.now()
	expiresAt, err := ResolveExpiry(now, input.ExpiresInDays, input.ExpiresAt)
	if err != nil {
		return Key{}, err
	}
	updated, err := s.Store.Renew(ctx, RenewRecordInput{
		WorkspaceID: ws, KeyID: kid, ExpectedRevision: input.ExpectedRevision, ExpiresAt: expiresAt,
		Event: Event{
			KeyID: kid, WorkspaceID: ws, Action: ActionRenewed, ActorID: principal.SubjectID,
			Summary: fmt.Sprintf("原位延长有效期至 %s（明文保持不变）", expiresAt.Format("2006-01-02")), CreatedAt: now,
		},
	})
	if err != nil {
		return Key{}, err
	}
	return s.hydrateSingleKey(ctx, principal, ws, updated)
}

func resolveOptionalExpiry(now time.Time, days *int, until *time.Time) (*time.Time, error) {
	if days == nil && until == nil {
		return nil, nil
	}
	resolved, err := ResolveExpiry(now, days, until)
	if err != nil {
		return nil, err
	}
	return &resolved, nil
}

// Rotate 原位轮换秘密并升级为 fok_v1，作废旧秘密并在响应中一次性返回新明文。
func (s Service) Rotate(ctx context.Context, principal iam.Principal, input RotateInput) (CreatedKey, error) {
	ws, kid, err := validateWorkspaceKeyMutation(principal, input.WorkspaceID, input.KeyID, input.ExpectedRevision)
	if err != nil {
		return CreatedKey{}, err
	}
	now := s.now()
	nextExpiry, err := resolveOptionalExpiry(now, input.ExpiresInDays, input.ExpiresAt)
	if err != nil {
		return CreatedKey{}, err
	}
	token, displayPrefix, hash, err := GenerateSecretMaterial(kid)
	if err != nil {
		return CreatedKey{}, err
	}
	updated, err := s.Store.Rotate(ctx, RotateRecordInput{
		WorkspaceID: ws, KeyID: kid, ExpectedRevision: input.ExpectedRevision,
		DisplayPrefix: displayPrefix, HashScheme: HashSchemeFokV1, SecretHash: hash, ExpiresAt: nextExpiry,
		Event: Event{
			KeyID: kid, WorkspaceID: ws, Action: ActionRotated, ActorID: principal.SubjectID,
			Summary: "轮换密钥秘密并升级为 fok_v1，旧秘密已立即失效", CreatedAt: now,
		},
	})
	if err != nil {
		return CreatedKey{}, err
	}
	key, err := s.hydrateSingleKey(ctx, principal, ws, updated)
	if err != nil {
		return CreatedKey{}, err
	}
	return CreatedKey{Key: key, Token: token}, nil
}

// Revoke 原子吊销 OpenAPI Key，使其立即在网关与运行准入链路失效。
func (s Service) Revoke(ctx context.Context, principal iam.Principal, workspaceID, keyID string, expectedRevision int64) (Key, error) {
	ws, kid := strings.TrimSpace(workspaceID), strings.TrimSpace(keyID)
	if ws == "" || kid == "" || expectedRevision < 1 {
		return Key{}, ErrInvalid
	}
	if !principal.CanManageWorkspace(ws) {
		return Key{}, ErrForbidden
	}
	now := s.now()
	updated, err := s.Store.Revoke(ctx, RevokeRecordInput{
		WorkspaceID:      ws,
		KeyID:            kid,
		ExpectedRevision: expectedRevision,
		RevokedAt:        now,
		RevokedBy:        principal.SubjectID,
		Event: Event{
			KeyID:       kid,
			WorkspaceID: ws,
			Action:      ActionRevoked,
			ActorID:     principal.SubjectID,
			Summary:     "管理员手动吊销密钥，所有外部接口访问已立即阻断",
			CreatedAt:   now,
		},
	})
	if err != nil {
		return Key{}, err
	}
	hydrated, err := s.hydrateKeys(ctx, principal, ws, []Key{updated})
	if err != nil {
		return Key{}, err
	}
	return hydrated[0], nil
}

// RebindOwner 由当前工作区管理员接管失效委托人的密钥身份，恢复委托人权限校验通过态。
func (s Service) RebindOwner(ctx context.Context, principal iam.Principal, workspaceID, keyID string, expectedRevision int64) (Key, error) {
	ws, kid := strings.TrimSpace(workspaceID), strings.TrimSpace(keyID)
	if ws == "" || kid == "" || expectedRevision < 1 {
		return Key{}, ErrInvalid
	}
	if !principal.CanManageWorkspace(ws) {
		return Key{}, ErrForbidden
	}
	now := s.now()
	updated, err := s.Store.RebindOwner(ctx, RebindOwnerRecordInput{
		WorkspaceID:      ws,
		KeyID:            kid,
		ExpectedRevision: expectedRevision,
		NewOwnerID:       principal.SubjectID,
		Event: Event{
			KeyID:       kid,
			WorkspaceID: ws,
			Action:      ActionOwnerRebound,
			ActorID:     principal.SubjectID,
			Summary:     "管理员接管密钥委托责任人并恢复有效性",
			CreatedAt:   now,
		},
	})
	if err != nil {
		return Key{}, err
	}
	hydrated, err := s.hydrateKeys(ctx, principal, ws, []Key{updated})
	if err != nil {
		return Key{}, err
	}
	return hydrated[0], nil
}

// Authenticate 解析并验证外部 Bearer OpenAPI Key，完成哈希比对、过期/吊销检查与委托人活跃权限复核。
func (s Service) Authenticate(ctx context.Context, bearerToken string) (Caller, error) {
	parsed, ok := ParseBearer(bearerToken)
	if !ok {
		return Caller{}, ErrInvalidToken
	}
	var rec StoredRecord
	var err error
	if parsed.Scheme == HashSchemeLegacyKsk {
		rec, err = s.Store.GetForAuthByHash(ctx, parsed.LookupHash)
	} else {
		rec, err = s.Store.GetForAuthByID(ctx, parsed.ID)
	}
	if err != nil {
		return Caller{}, ErrInvalidToken
	}
	now := s.now()
	if rec.Key.RevokedAt != nil || !now.Before(rec.Key.ExpiresAt) || !VerifyHash(rec.Key.HashScheme, rec.SecretHash, parsed) {
		return Caller{}, ErrInvalidToken
	}
	if !s.isOwnerActive(ctx, iam.Principal{}, rec.Key.WorkspaceID, rec.Key.CreatedBy) {
		return Caller{}, ErrOwnerInactive
	}
	s.touchLastUsed(ctx, rec.Key.ID, rec.Key.LastUsedAt, now)
	return Caller{
		KeyID:             rec.Key.ID,
		WorkspaceID:       rec.Key.WorkspaceID,
		OwnerSubjectID:    rec.Key.CreatedBy,
		HashScheme:        rec.Key.HashScheme,
		LegacyConstraints: rec.Key.LegacyConstraints,
		Grants:            rec.Key.Grants,
	}, nil
}

func (s Service) touchLastUsed(ctx context.Context, keyID string, current *time.Time, now time.Time) {
	threshold := now.Add(-LastUsedTouchThrottle)
	if current != nil && current.After(threshold) {
		return
	}
	if s.TouchSync {
		_ = s.Store.TouchLastUsed(ctx, keyID, now, threshold)
		return
	}
	go func(parent context.Context) {
		bgCtx, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
		defer cancel()
		_ = s.Store.TouchLastUsed(bgCtx, keyID, now, threshold)
	}(ctx)
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
