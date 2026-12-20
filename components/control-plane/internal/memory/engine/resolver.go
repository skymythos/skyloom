package engine

import (
	"context"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// ScopeInput 描述一次对话或执行上下文对 3 层 Base Share 与隐私防火墙的输入要素。
type ScopeInput struct {
	Owner               string
	SharedOwner         string
	Agent               string
	Workspace           string
	Project             string
	AudienceKind        string
	AudienceID          string
	Kind                string
	IncludePersonalBase bool
	IsExternalIM        bool
	IsMultiUserSession  bool
	SourceSeqMinByScope map[string]int64
}

// ResolveReadChain 根据上下文计算可写局部域、只读 Base Share 继承链，并强制执行隐私防火墙裁剪。
func ResolveReadChain(in ScopeInput) store.ReadChain {
	writable := store.Scope{
		Owner:        strings.TrimSpace(in.Owner),
		Agent:        strings.TrimSpace(in.Agent),
		Workspace:    strings.TrimSpace(in.Workspace),
		Project:      strings.TrimSpace(in.Project),
		AudienceKind: strings.TrimSpace(in.AudienceKind),
		AudienceID:   strings.TrimSpace(in.AudienceID),
		Kind:         strings.TrimSpace(in.Kind),
	}.Normalize()

	mounts := []store.MountPoint{
		{MountAlias: "current", Scope: writable, ScopeLevel: 0, ReadOnly: false},
	}
	seen := map[string]struct{}{scopeKey(writable): {}}

	appendMount := func(alias string, sc store.Scope, level int) {
		norm := sc.Normalize()
		if !norm.Valid() || isFirewallBlocked(in, norm) {
			return
		}
		k := scopeKey(norm)
		if _, exists := seen[k]; exists {
			return
		}
		seen[k] = struct{}{}
		mounts = append(mounts, store.MountPoint{
			MountAlias: alias,
			Scope:      norm,
			ScopeLevel: level,
			ReadOnly:   true,
		})
	}

	sharedOwner := strings.TrimSpace(in.SharedOwner)
	if sharedOwner == "" {
		sharedOwner = writable.Owner
	}

	// 第 2 层：Workspace / Role 共享基座（剥离 Project/AudienceID，保留团队共享约定）
	if writable.Workspace != "" {
		appendMount("shared/workspace", store.Scope{
			Owner:        sharedOwner,
			Agent:        writable.Agent,
			Workspace:    writable.Workspace,
			AudienceKind: sharedAudienceKind(writable.AudienceKind),
			Kind:         writable.Kind,
		}, 1)
	}
	// 第 3 层：Global 员工或项目级基座
	if writable.Project != "" || writable.Workspace != "" {
		appendMount("shared/global", store.Scope{
			Owner:        sharedOwner,
			Agent:        writable.Agent,
			AudienceKind: sharedAudienceKind(writable.AudienceKind),
			Kind:         writable.Kind,
		}, 2)
	}
	// 可选：仅当前仅限 Owner 私聊场景允许叠加 Personal Base
	if in.IncludePersonalBase && allowsPersonalBase(in) && writable.Kind != "personal" {
		appendMount("shared/personal", store.Scope{
			Owner:        writable.Owner,
			Agent:        "root",
			AudienceKind: "personal",
			Kind:         "personal",
		}, 1)
	}

	return store.ReadChain{Writable: writable, Mounts: mounts}
}

func allowsPersonalBase(in ScopeInput) bool {
	if in.IsExternalIM || in.IsMultiUserSession {
		return false
	}
	switch strings.TrimSpace(in.Kind) {
	case "groupchat", "role", "automation":
		return false
	default:
		return true
	}
}

func isFirewallBlocked(in ScopeInput, candidate store.Scope) bool {
	if in.IsMultiUserSession && candidate.AudienceKind == "direct_user" {
		return true
	}
	if allowsPersonalBase(in) {
		return false
	}
	return candidate.Kind == "personal" || candidate.AudienceKind == "personal" && in.Kind != "personal" && in.Kind != "project"
}

func sharedAudienceKind(kind string) string {
	switch strings.TrimSpace(kind) {
	case "personal", "direct_user", "group", "":
		return "shared"
	default:
		return strings.TrimSpace(kind)
	}
}

// RequiresHumanApproval 返回该记忆域的自动沉淀是否必须经过 candidate -> approved 审批流。
func RequiresHumanApproval(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "automation", "role":
		return true
	default:
		return false
	}
}

// PromoteToBase 将局部验证通过的 L1 文档显式提升并复制写入目标共享 Base Share 作用域。
func PromoteToBase(
	ctx context.Context,
	s store.Store,
	fromScope store.Scope,
	docID string,
	targetBase store.Scope,
	actor store.Actor,
) (store.Document, error) {
	if s == nil || !fromScope.Valid() || !targetBase.Valid() || strings.TrimSpace(docID) == "" {
		return store.Document{}, store.ErrInvalid
	}
	src, err := s.GetByID(ctx, fromScope, docID)
	if err != nil {
		return store.Document{}, err
	}
	if src.Level != store.LevelTopic {
		return store.Document{}, store.ErrInvalid
	}
	targetNorm := targetBase.Normalize()
	if targetNorm == src.Scope.Normalize() {
		return src, nil
	}
	revState := store.ReviewNone
	if RequiresHumanApproval(targetNorm.Kind) {
		revState = store.ReviewApproved
	}
	srcRef := map[string]any{
		"promotedFromDocId": src.ID,
		"promotedFromKind":  src.Scope.Kind,
	}
	return upsertPromotedTopic(ctx, s, targetNorm, src, revState, srcRef, actor)
}

func upsertPromotedTopic(
	ctx context.Context,
	s store.Store,
	targetNorm store.Scope,
	src store.Document,
	revState store.ReviewState,
	srcRef map[string]any,
	actor store.Actor,
) (store.Document, error) {
	doc := store.Document{
		Level:             store.LevelTopic,
		VirtualPath:       src.VirtualPath,
		Title:             src.Title,
		Summary:           src.Summary,
		Type:              src.Type,
		Status:            store.StatusActive,
		ReviewState:       revState,
		TrustTier:         store.TrustTaskEvidence,
		Enabled:           true,
		Pinned:            src.Pinned,
		BodyMarkdown:      src.BodyMarkdown,
		StructuredPayload: src.StructuredPayload,
		Metadata:          src.Metadata,
		SourceRef:         srcRef,
	}
	var expectedRev uint64
	if existing, err := s.GetByPath(ctx, targetNorm, src.VirtualPath); err == nil {
		doc.ID = existing.ID
		expectedRev = existing.Revision
	}
	return s.Upsert(ctx, store.UpsertCommand{
		Scope:            targetNorm,
		ExpectedRevision: expectedRev,
		Actor:            actor,
		Event:            "PROMOTE_TO_BASE",
		Reason:           "promote from " + src.Scope.Kind,
		Document:         doc,
	})
}

func scopeKey(s store.Scope) string {
	n := s.Normalize()
	return strings.Join([]string{n.Owner, n.Agent, n.Workspace, n.Project, n.AudienceKind, n.AudienceID, n.Kind}, "|")
}
