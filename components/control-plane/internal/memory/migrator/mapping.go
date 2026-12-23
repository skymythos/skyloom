// Package migrator 实现策略 B 原地零向量/零 LLM 迁移：从旧 Mem0 Schema 只读搬迁至 fusion_agent_memory。
package migrator

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

var validSchemaPattern = regexp.MustCompile(`\A[a-z][a-z0-9_]{0,62}\z`)

// LegacyRow 描述旧 fusion_mem0_memories 表的一行只读记录。
type LegacyRow struct {
	ID      string
	Payload map[string]any
}

// MappedDoc 保存从旧记录零重算映射得到的目标文档与可选替代链指向。
type MappedDoc struct {
	Document       store.Document
	SupersededByID string
	AutoCompact    bool
	StructuredRaw  []byte
	MetadataRaw    []byte
	SourceRaw      []byte
	HeadTokens     string
	BodyTokens     string
}

func validateSchemaName(name, fallback string) (string, error) {
	s := strings.TrimSpace(name)
	if s == "" {
		s = fallback
	}
	if !validSchemaPattern.MatchString(s) {
		return "", fmt.Errorf("invalid postgres schema name %q", s)
	}
	return s, nil
}

// MapLegacyRow 将旧 Mem0 payload 无损映射为 fusion_agent_memory 文档，保留原 UUID 并应用安全巩固策略。
func MapLegacyRow(row LegacyRow, now time.Time) (MappedDoc, error) {
	id := strings.TrimSpace(row.ID)
	if id == "" || row.Payload == nil {
		return MappedDoc{}, store.ErrInvalid
	}
	scope := inferScope(row.Payload)
	exp, empExcluded := extractEmployeeExperience(row.Payload)
	body := stringVal(row.Payload["data"])
	title := firstNonEmpty(stringVal(row.Payload["title"]), stringVal(exp["title"]), summarizeLine(body))
	reviewState := parseReviewState(firstNonEmpty(stringVal(row.Payload["review_state"]), stringVal(exp["state"])))
	enabled := boolVal(row.Payload["enabled"], !empExcluded)
	pinned := boolVal(row.Payload["pinned"], false)
	createdAt := parseTime(row.Payload["created_at"], now)
	updatedAt := parseTime(row.Payload["updated_at"], createdAt)
	expiresAt := parseOptionalTime(row.Payload["expiration_date"])

	meta := extractCustomMetadata(row.Payload)
	meta["migrated_from"] = "fusion_memory"

	memType := classifyLegacyType(firstNonEmpty(stringVal(row.Payload["kind"]), stringVal(exp["kind"])), meta["category"])
	status := store.StatusActive
	supersededBy := strings.TrimSpace(stringVal(row.Payload["superseded_by"]))
	if supersededBy != "" {
		status = store.StatusSuperseded
	}

	autoCompact := scope.Kind != "groupchat" && (scope.Kind != "automation" || reviewState != store.ReviewApproved)
	vpath := legacyVirtualPath(id, scope, memType, autoCompact)

	doc := store.Document{
		ID:           id,
		Scope:        scope,
		Level:        store.LevelTopic,
		VirtualPath:  vpath,
		Title:        title,
		Summary:      summarizeLine(body),
		Type:         memType,
		Status:       status,
		ReviewState:  reviewState,
		TrustTier:    store.TrustOwnerSession,
		Enabled:      enabled,
		Pinned:       pinned,
		BodyMarkdown: body,
		Metadata:     meta,
		Revision:     parseRevision(row.Payload["revision"]),
		ExpiresAt:    expiresAt,
		CreatedAt:    createdAt,
		UpdatedAt:    updatedAt,
	}
	return buildMappedDoc(doc, supersededBy, autoCompact, vpath, title, body, meta)
}

func classifyLegacyType(rawKind, rawCat any) store.MemoryType {
	kind := strings.ToLower(strings.TrimSpace(stringVal(rawKind)))
	cat := strings.ToLower(strings.TrimSpace(stringVal(rawCat)))
	if kind == "method" || cat == "method" {
		return store.TypeMethod
	}
	if kind == "instruction" || cat == "preference" || cat == "instruction" {
		return store.TypeInstruction
	}
	return store.TypeFact
}

func extractEmployeeExperience(payload map[string]any) (map[string]any, bool) {
	emp, ok := payload["employee"].(map[string]any)
	if !ok {
		return nil, false
	}
	excluded := boolVal(emp["excluded"], false)
	exp, _ := emp["experience"].(map[string]any)
	return exp, excluded
}

func legacyVirtualPath(id string, scope store.Scope, memType store.MemoryType, autoCompact bool) string {
	if autoCompact && scope.Kind == "personal" && memType == store.TypeMethod {
		return fmt.Sprintf("methods/migrated-%s.md", id)
	}
	return fmt.Sprintf("migrated/%s.md", id)
}

func buildMappedDoc(
	doc store.Document,
	supersededBy string,
	autoCompact bool,
	vpath, title, body string,
	meta map[string]any,
) (MappedDoc, error) {
	structuredRaw, _ := json.Marshal(map[string]any{"legacySource": "mem0", "autoCompactEligible": autoCompact})
	metaRaw, _ := json.Marshal(meta)
	return MappedDoc{
		Document:       doc,
		SupersededByID: supersededBy,
		AutoCompact:    autoCompact,
		StructuredRaw:  structuredRaw,
		MetadataRaw:    metaRaw,
		SourceRaw:      []byte("{}"),
		HeadTokens:     store.BuildTokens(strings.TrimSpace(title + " " + vpath + " " + stringVal(meta["category"]))),
		BodyTokens:     store.BuildTokens(body),
	}, nil
}

func inferScope(payload map[string]any) store.Scope {
	fs, hasFS := payload["fusion_scope"].(map[string]any)
	rawUser := strings.TrimSpace(stringVal(payload["user_id"]))
	userOwner := rawUser
	if trimmed, ok := strings.CutPrefix(rawUser, "workspace:"); ok {
		userOwner = trimmed
	}
	owner := firstNonEmpty(stringVal(fs["owner"]), stringVal(payload["owner"]), userOwner)
	if owner == "" {
		owner = "legacy-unknown"
	}
	kind := firstNonEmpty(stringVal(fs["kind"]), stringVal(payload["scope_kind"]))
	if kind == "" {
		kind = inferScopeKind(payload, rawUser)
	}
	agent := stringVal(payload["agent_id"])
	if hasFS {
		if rawAgent, ok := fs["agent"]; ok {
			agent = strings.TrimSpace(stringVal(rawAgent))
			if agent == "" && kind != "personal" {
				agent = stringVal(payload["agent_id"])
			}
		}
	}
	workspace := firstNonEmpty(stringVal(fs["workspace"]), stringVal(payload["workspace_id"]))
	project := firstNonEmpty(stringVal(fs["project"]), stringVal(payload["project_id"]))
	audKind := firstNonEmpty(stringVal(fs["audience_kind"]), stringVal(fs["audience"]), stringVal(payload["audience_kind"]))
	if audKind == "" && (kind == "groupchat" || kind == "automation") {
		audKind = "shared"
	}
	audID := firstNonEmpty(stringVal(fs["audience_id"]), stringVal(payload["audience_id"]))
	return store.Scope{
		Owner:        owner,
		Agent:        agent,
		Workspace:    workspace,
		Project:      project,
		AudienceKind: audKind,
		AudienceID:   audID,
		Kind:         kind,
	}.Normalize()
}

func inferScopeKind(payload map[string]any, rawUser string) string {
	runID := strings.TrimSpace(stringVal(payload["run_id"]))
	switch {
	case strings.Contains(runID, "groupchat"):
		return "groupchat"
	case strings.Contains(runID, "automation") || strings.HasPrefix(rawUser, "workspace:"):
		return "automation"
	case strings.TrimSpace(stringVal(payload["project_id"])) != "":
		return "project"
	case strings.TrimSpace(stringVal(payload["agent_id"])) != "" && stringVal(payload["agent_id"]) != "root":
		return "employee"
	default:
		return "personal"
	}
}

func extractCustomMetadata(payload map[string]any) map[string]any {
	reserved := map[string]struct{}{
		"data": {}, "user_id": {}, "agent_id": {}, "run_id": {}, "created_at": {}, "updated_at": {},
		"expiration_date": {}, "hash": {}, "superseded_by": {},
	}
	out := make(map[string]any)
	for k, v := range payload {
		if _, skip := reserved[k]; !skip {
			out[k] = v
		}
	}
	return maps.Clone(out)
}

func parseReviewState(raw string) store.ReviewState {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "candidate":
		return store.ReviewCandidate
	case "approved":
		return store.ReviewApproved
	case "rejected":
		return store.ReviewRejected
	default:
		return store.ReviewNone
	}
}

func stringVal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func boolVal(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func parseRevision(v any) uint64 {
	switch val := v.(type) {
	case float64:
		if val >= 1 {
			return uint64(val)
		}
	case int64:
		if val >= 1 {
			return uint64(val)
		}
	}
	return 1
}

func parseTime(v any, fallback time.Time) time.Time {
	if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(s)); err == nil {
			return parsed.UTC()
		}
	}
	return fallback.UTC()
}

func parseOptionalTime(v any) *time.Time {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if parsed, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			utc := parsed.UTC()
			return &utc
		}
	}
	return nil
}

func summarizeLine(body string) string {
	s := strings.TrimSpace(body)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	runes := []rune(s)
	if len(runes) > 160 {
		return string(runes[:160])
	}
	return s
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
