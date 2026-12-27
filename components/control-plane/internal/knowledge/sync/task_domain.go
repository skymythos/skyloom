package documentsync

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

// SelectionRule 按顺序覆盖某个来源子树的包含状态，允许在排除目录中重新包含文档。
type SelectionRule struct {
	ID      string `json:"id"`
	Include bool   `json:"include"`
}

// Selection 用稳定来源ID表达范围；Rules非空时是唯一执行定义。
// Include和Exclude仅作为旧客户端的兼容投影，不再重复执行。
type Selection struct {
	Include []string          `json:"include"`
	Exclude []string          `json:"exclude"`
	Rules   []SelectionRule   `json:"rules,omitempty"`
	Labels  map[string]string `json:"labels,omitempty"`
}

func (s Selection) validate() error {
	if len(s.Rules) > 0 {
		return validateSelectionRules(s.Rules)
	}
	if len(s.Include) == 0 || len(s.Include)+len(s.Exclude) > 200 {
		return ErrInvalid
	}
	for _, id := range append(slices.Clone(s.Include), s.Exclude...) {
		if blank(id) || len(id) > 1024 {
			return ErrInvalid
		}
	}
	return nil
}

func validateSelectionRules(rules []SelectionRule) error {
	if len(rules) > 200 {
		return ErrInvalid
	}
	included := false
	for _, rule := range rules {
		if blank(rule.ID) || len(rule.ID) > 1024 {
			return ErrInvalid
		}
		included = included || rule.Include
	}
	if !included {
		return ErrInvalid
	}
	return nil
}

// TaskConfig 是用户配置；运行游标与租约仍由SourceRoot单独管理。
type TaskConfig struct {
	ConnectorRevision uint64    `json:"connectorRevision,omitempty"`
	ExposureRevision  uint64    `json:"exposureRevision,omitempty"`
	ExecutionAfter    time.Time `json:"executionAfter,omitzero"`
	Name              string    `json:"name"`
	SourceType        string    `json:"sourceType"`
	ConnectorID       string    `json:"connectorId"`
	AuthorizationID   string    `json:"authorizationId,omitempty"`
	OwnerUserID       string    `json:"ownerUserId"`
	OrganizationID    string    `json:"organizationId,omitempty"`
	KnowledgeBaseID   string    `json:"knowledgeBaseId"`
	FolderPath        string    `json:"folderPath"`
	Repository        string    `json:"repository,omitempty"`
	APISourceName     string    `json:"apiSourceName,omitempty"`
	Selection         Selection `json:"selection"`
	Frequency         string    `json:"frequency"`
	Deleted           bool      `json:"deleted,omitempty"`
	MigrationRequired bool      `json:"migrationRequired,omitempty"`
	LegacyProjectID   string    `json:"legacyProjectId,omitempty"`
}

func (t TaskConfig) Validate() error {
	if blank(t.Name) || len(t.Name) > 160 {
		return ErrInvalid
	}
	if t.MigrationRequired {
		return nil
	}
	if blank(t.OwnerUserID) || blank(t.KnowledgeBaseID) || !validFolder(t.FolderPath) {
		return ErrInvalid
	}
	if t.SourceType == "api" {
		return t.validateAPISource()
	}
	return t.validatePullSource()
}

func (t TaskConfig) validateAPISource() error {
	if t.Frequency != "push" || blank(t.APISourceName) {
		return ErrInvalid
	}
	return nil
}

func (t TaskConfig) validatePullSource() error {
	if blank(t.ConnectorID) || !slices.Contains([]string{"feishu", "lark", "slack", "dingtalk", "wecom", "github_wiki"}, t.SourceType) {
		return ErrInvalid
	}
	if !slices.Contains([]string{"15", "60", "1440", "manual"}, t.Frequency) {
		return ErrInvalid
	}
	return t.Selection.validate()
}

func validFolder(value string) bool {
	if value == "" {
		return true
	}
	return !strings.ContainsAny(value, "\\\x00") && !strings.HasPrefix(value, "/") && path.Clean(value) == value && value != "." && value != ".." && !strings.HasPrefix(value, "../")
}

// TargetScope 隔离真实知识库与目标目录，旧根继续使用原项目作用域。
func (r SourceRoot) TargetScope() string {
	if r.Task == nil || r.Task.MigrationRequired {
		return r.ProjectID
	}
	sum := sha256.Sum256([]byte(r.Task.KnowledgeBaseID + "\x00" + r.Task.FolderPath))
	return "knowledge:" + hex.EncodeToString(sum[:])
}

func (d SourceDocument) targetScope() string {
	if d.TargetScope != "" {
		return d.TargetScope
	}
	return d.ProjectID
}

func cloneTask(value *TaskConfig) *TaskConfig {
	if value == nil {
		return nil
	}
	result := *value
	result.Selection.Include = slices.Clone(value.Selection.Include)
	result.Selection.Exclude = slices.Clone(value.Selection.Exclude)
	result.Selection.Rules = slices.Clone(value.Selection.Rules)
	result.Selection.Labels = maps.Clone(value.Selection.Labels)
	return &result
}

// Capability 是平台级同步许可，与服务启用、工作区开放和个人授权分别保存。
type Capability struct {
	ConnectorID         string `json:"connectorId"`
	DocumentSyncEnabled bool   `json:"documentSyncEnabled"`
	Revision            uint64 `json:"revision"`
}
