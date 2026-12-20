// Package rolememory 提供角色（Agent）记忆的隔离存储与调用冻结（C1a）。
//
// Control Plane 提供当前 IAM、会话与角色权威，Runner 只接收调用冻结内容。
// 正文存放于 Mem0；PostgreSQL 业务记录保存执行输入、贡献引用和设置。
//
// 设计要点：
//   - 基础人格（Agent + Release）只以不可变引用（ReleaseRef）进入 Frame 与快照，
//     本包没有任何写入基础人格的入口。
//   - 正文权威委托 Mem0；
//     Scope 到其 (UserID, WorkspaceID, ProjectID) 槽位的编码封装在包内，
//     编码值只用于存储分区，不证明权限。
//   - 每次读、写、冻结、重放都先经 Authorizer 对真实 Principal + Scope 做当前授权，
//     缺失或依赖失败时失败关闭；Frame 可被任意构造，不构成授权。
//   - Scope 授权不证明 Frame.Release 或 invocation 属于当前执行：这是 InvocationAuthorizer
//     （可选端口）与 C1b 真实执行权威的边界，本包不宣称已覆盖固定 Release/执行实例授权。
//   - 已收束的 invocation 由 Discard 写入最小终态墓碑，之后 Freeze/Replay 一律拒绝。
//   - user 受众必须等于 owner；group 必须由显式群受众权威核对当前共享授权。
package rolememory

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

const (
	// MaxSnapshotEntries 与 MaxSnapshotBytes 沿用 Workflow 项目记忆冻结上限：
	// 按原生检索顺序选择可容纳的完整条目；字节数按 Title+Content 计。
	MaxSnapshotEntries = 64
	MaxSnapshotBytes   = 128 << 10

	maxIdentifierBytes = 128
	maxTitleRunes      = 200
	// maxEntryContentBytes 与 projectmemory 单条正文上限一致，在入口处提前给出 ErrInvalid。
	maxEntryContentBytes = 64 << 10

	scopeKeyVersion   = "fusion/role-memory/scope/v1"
	bindingKeyVersion = "fusion/role-memory/binding/v1"
)

var (
	// ErrInvalid 表示调用方输入不合法（标识符、正文、Frame 结构等）。
	ErrInvalid = errors.New("role memory invalid")
	// ErrForbidden 表示当前授权、受众或写入来源不允许该操作。
	ErrForbidden = errors.New("role memory forbidden")
	// ErrConflict 表示 CAS 版本冲突、幂等键复用不同内容，或 invocation 绑定不一致。
	ErrConflict = errors.New("role memory conflict")
	// ErrNotFound 表示条目或调用快照不存在。
	ErrNotFound = errors.New("role memory not found")
	// ErrUnavailable 表示依赖故障、存储损坏或不安全路径；调用方必须失败关闭。
	ErrUnavailable = errors.New("role memory unavailable")
	// ErrClosed 表示 invocation 已收束（有终态墓碑），不再冻结或重放记忆。
	ErrClosed = errors.New("role memory invocation closed")
	// ErrTooLarge 表示冻结内容超过 64 项或 128KiB。
	ErrTooLarge = errors.New("role memory snapshot too large")
)

// EntryKind 区分记忆条目的语义：偏好只属于 Agent + 本人并跨 workspace，
// 业务记忆按 workspace/project 精确匹配。
type EntryKind string

const (
	KindPreference EntryKind = "preference"
	KindBusiness   EntryKind = "business"
)

// AudienceKind 是受众类型。本增量只实现 user。
type AudienceKind string

const (
	AudienceUser  AudienceKind = "user"
	AudienceGroup AudienceKind = "group"
)

// Audience 只能由服务端解析器产生，不得来自请求体、模型参数或 IM 正文。
type Audience struct {
	Kind AudienceKind `json:"kind"`
	ID   string       `json:"id"`
}

// ReleaseRef 是 Agent 已发布版本的不可变引用。记忆既不写入也不改变它。
type ReleaseRef struct {
	ReleaseID     string `json:"releaseId"`
	ReleaseDigest string `json:"releaseDigest"`
}

// Scope 是记忆的真实作用域。偏好的 WorkspaceID/ProjectID 必须为空（跨 workspace）；
// 业务记忆必须有 WorkspaceID，ProjectID 为空表示 workspace 级，与任何项目级互不级联。
type Scope struct {
	AgentID     string    `json:"agentId"`
	Kind        EntryKind `json:"kind"`
	Audience    Audience  `json:"audience"`
	WorkspaceID string    `json:"workspaceId,omitempty"`
	ProjectID   string    `json:"projectId,omitempty"`
}

// Frame 是一次调用的完整上下文，全部字段应由服务端解析。它可被任意构造，
// 因此只有与真实 Principal 一致且通过 Authorizer 才有效。
type Frame struct {
	Query       string     `json:"query,omitempty"`
	OwnerID     string     `json:"ownerId"`
	AgentID     string     `json:"agentId"`
	Release     ReleaseRef `json:"release"`
	Audience    Audience   `json:"audience"`
	WorkspaceID string     `json:"workspaceId"`
	ProjectID   string     `json:"projectId,omitempty"`
}

// Entry 是权威正文的当前版本投影。
type Entry struct {
	ID                   string    `json:"id"`
	Scope                Scope     `json:"scope"`
	Title                string    `json:"title"`
	Content              string    `json:"content"`
	Revision             uint64    `json:"revision"`
	Disabled             bool      `json:"disabled"`
	Deleted              bool      `json:"deleted"`
	SourceConversationID string    `json:"sourceConversationId,omitempty"`
	SourceTurnID         string    `json:"sourceTurnId,omitempty"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// WriteOrigin 声明写入来源。C1a 只接受用户显式写入；模型/贡献写入属于 C2。
type WriteOrigin string

const (
	OriginUser  WriteOrigin = "user_explicit"
	OriginModel WriteOrigin = "model"
)

// permits 判定来源能否写入该类条目。偏好永远只允许用户显式写入；
// 业务记忆在 C1a 同样只允许用户，贡献通道由 C2 显式扩展。
func (o WriteOrigin) permits(EntryKind) error {
	switch o {
	case OriginUser:
		return nil
	case OriginModel:
		return fmt.Errorf("%w: model writes are not allowed", ErrForbidden)
	default:
		return fmt.Errorf("%w: write origin is required", ErrInvalid)
	}
}

// requireOwnedUser 是受众闸门：仅 user 受众且 ID 等于 owner 通过。
// group 与未知受众返回 ErrForbidden，调用方必须在任何存储/授权访问之前调用。
func (a Audience) requireOwnedUser(owner string, groups ...bool) error {
	switch a.Kind {
	case AudienceUser:
	case AudienceGroup:
		if len(groups) > 0 && groups[0] && validIdentifier(a.ID) {
			return nil
		}
		return fmt.Errorf("%w: group audience is not supported", ErrForbidden)
	default:
		return fmt.Errorf("%w: unknown audience", ErrForbidden)
	}
	if !validIdentifier(a.ID) {
		return fmt.Errorf("%w: audience id", ErrInvalid)
	}
	if a.ID != owner {
		return fmt.Errorf("%w: audience is not the owner", ErrForbidden)
	}
	return nil
}

// validateFor 校验 Scope 结构，并要求受众是 owner 本人（受众闸门先于结构校验）。
func (s Scope) validateFor(owner string, groups ...bool) error {
	if err := s.Audience.requireOwnedUser(owner, groups...); err != nil {
		return err
	}
	if !validIdentifier(s.AgentID) {
		return fmt.Errorf("%w: agent id", ErrInvalid)
	}
	switch s.Kind {
	case KindPreference:
		if s.WorkspaceID != "" || s.ProjectID != "" {
			return fmt.Errorf("%w: preference scope spans workspaces", ErrInvalid)
		}
	case KindBusiness:
		if !validIdentifier(s.WorkspaceID) || (s.ProjectID != "" && !validIdentifier(s.ProjectID)) {
			return fmt.Errorf("%w: workspace or project id", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: entry kind", ErrInvalid)
	}
	return nil
}

// scopes 校验 Frame 并派生本次调用读取的两个 Scope（偏好在前，业务在后）。
func (f Frame) scopes(groups ...bool) (Scope, Scope, error) {
	if err := f.Audience.requireOwnedUser(f.OwnerID, groups...); err != nil {
		return Scope{}, Scope{}, err
	}
	if !validIdentifier(f.OwnerID) || !validIdentifier(f.AgentID) || !validIdentifier(f.Release.ReleaseID) || !validIdentifier(f.Release.ReleaseDigest) {
		return Scope{}, Scope{}, fmt.Errorf("%w: frame identity", ErrInvalid)
	}
	preference := Scope{AgentID: f.AgentID, Kind: KindPreference, Audience: f.Audience}
	business := Scope{AgentID: f.AgentID, Kind: KindBusiness, Audience: f.Audience, WorkspaceID: f.WorkspaceID, ProjectID: f.ProjectID}
	if err := business.validateFor(f.OwnerID, groups...); err != nil {
		return Scope{}, Scope{}, err
	}
	return preference, business, nil
}

// admitPrincipal 拒绝未激活主体，返回真实 owner。
func admitPrincipal(principal identity.Principal) (string, error) {
	if principal.Status != identity.UserActive {
		return "", fmt.Errorf("%w: principal is not active", ErrForbidden)
	}
	if !validIdentifier(principal.SubjectID) {
		return "", fmt.Errorf("%w: principal subject", ErrInvalid)
	}
	return principal.SubjectID, nil
}

// tuple 以长度前缀编码有序字段，消除 ("a","bc") 与 ("ab","c") 之类的拼接歧义。
type tuple struct{ buf bytes.Buffer }

func (t *tuple) str(value string) *tuple {
	var size [binary.MaxVarintLen64]byte
	t.buf.Write(size[:binary.PutUvarint(size[:], uint64(len(value)))])
	t.buf.WriteString(value)
	return t
}

// optional 用显式在场标记区分“未设置”与合法的空/占位值，
// 使“无项目”永远不与任何合法 ProjectID 碰撞。
func (t *tuple) optional(value string) *tuple {
	if value == "" {
		t.buf.WriteByte(0)
		return t
	}
	t.buf.WriteByte(1)
	return t.str(value)
}

func (t *tuple) sum() string {
	digest := sha256.Sum256(t.buf.Bytes())
	return hex.EncodeToString(digest[:])
}

// storageKey 是版本化规范元组的完整 SHA256，区分 kind 与全部 scope 字段。
// 它只决定存储位置；知道该值不构成任何权限。
func (s Scope) storageKey() string {
	t := (&tuple{}).str(scopeKeyVersion).str(string(s.Kind)).str(s.AgentID).str(string(s.Audience.Kind)).str(s.Audience.ID)
	if s.Kind == KindBusiness {
		t.str(s.WorkspaceID).optional(s.ProjectID)
	}
	return t.sum()
}

const storageEntriesProject = "entries"

// storage 将已授权范围编码为 Mem0 分区；UserID 使用受众命名空间，不能作为 IAM 用户 ID。
func (s Scope) storage() projectmemory.Scope {
	workspace, project := s.WorkspaceID, s.ProjectID
	if workspace == "" {
		workspace = "global"
	}
	if project == "" {
		project = "none"
	}
	audience := string(s.Audience.Kind) + ":" + s.Audience.ID
	return projectmemory.Scope{UserID: audience, AgentID: s.AgentID, WorkspaceID: workspace, ProjectID: project, AudienceID: audience, Kind: "role:" + string(s.Kind)}
}

// bindingDigest 把 invocation 与完整 Frame 绑定为一个摘要。
func bindingDigest(invocationID string, f Frame) string {
	return (&tuple{}).str(bindingKeyVersion).str(invocationID).str(f.OwnerID).str(f.AgentID).
		str(f.Release.ReleaseID).str(f.Release.ReleaseDigest).str(string(f.Audience.Kind)).str(f.Audience.ID).
		str(f.WorkspaceID).optional(f.ProjectID).sum()
}

// validIdentifier 与既有角色记忆标识符规则一致：128 字节内的 [A-Za-z0-9._:-]。
func validIdentifier(value string) bool {
	if value == "" || len(value) > maxIdentifierBytes || value == "." || value == ".." {
		return false
	}
	for _, character := range value {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || strings.ContainsRune("._:-", character) {
			continue
		}
		return false
	}
	return true
}

// validEntryID 用作文件名，仅允许小写字母数字与 ._-，避免大小写不敏感文件系统上不同 ID 共用同一文件。
func validEntryID(value string) bool {
	if value == "" || len(value) > maxIdentifierBytes {
		return false
	}
	for index, character := range value {
		alnum := character >= 'a' && character <= 'z' || character >= '0' && character <= '9'
		if alnum || index > 0 && strings.ContainsRune("._-", character) {
			continue
		}
		return false
	}
	return true
}

// normalizeText 校验并规整标题与正文：标题单行、无控制字符，正文非空、UTF-8、无 NUL。
func normalizeText(title, content string) (string, string, error) {
	title, content = strings.TrimSpace(title), strings.TrimSpace(content)
	if title == "" || utf8.RuneCountInString(title) > maxTitleRunes || !utf8.ValidString(title) || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return "", "", fmt.Errorf("%w: title", ErrInvalid)
	}
	if content == "" || len(content) > maxEntryContentBytes || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return "", "", fmt.Errorf("%w: content", ErrInvalid)
	}
	return title, content, nil
}
