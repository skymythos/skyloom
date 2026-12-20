package rolememory

import (
	"context"
	"errors"
	"fmt"

	"sort"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

// Action 是需要当前授权的操作类型。
type Action string

const (
	ActionRead   Action = "read"
	ActionWrite  Action = "write"
	ActionFreeze Action = "freeze"
	ActionReplay Action = "replay"
)

// Authorizer 是角色记忆的当前授权端口。
//
// input：真实 Principal、操作与真实 Scope（不是存储哈希）。
// output：nil 表示当前允许；errors.Is(err, ErrForbidden) 表示明确拒绝；
// 其他错误视为依赖故障。二者都使调用失败关闭且不读取、不返回任何记忆。
// 权威实现（Agent 可读、Workspace 成员、撤权事务屏障）由 C1b 提供；
// 本包不假称已完成跨服务原子撤权：授权通过与结果返回之间的撤权不在本包的保证内。
type Authorizer interface {
	AuthorizeRoleMemory(ctx context.Context, principal identity.Principal, action Action, scope Scope) error
}

// InvocationClaim 是调用方声称的执行实例：invocation 与完整 Frame（含固定 Release）。
type InvocationClaim struct {
	InvocationID string
	Frame        Frame
}

// InvocationAuthorizer 是调用级授权端口（可选）。
//
// Authorizer 只看到 Scope，无法证明 Frame.Release 是该 Agent 当前固定的发布版本，
// 也无法证明 invocation 属于该 Principal 正在执行的实例；Frame 由调用方填写，active Principal
// 与可任意构造的 Frame 同样不构成这类证明。配置本端口后，Freeze/Replay 在 Scope 授权之后、
// 读取任何回执或条目之前调用它，返回 ErrForbidden 表示拒绝，其他错误按依赖故障失败关闭。
// 未配置时本包只提供 Scope 授权，Release/invocation 归属由 C1b 用真实执行权威接线核对，
// 不得把 Scope 授权表述为已覆盖固定 Release 或执行实例。
type InvocationAuthorizer interface {
	AuthorizeInvocation(ctx context.Context, principal identity.Principal, action Action, claim InvocationClaim) error
}

// InvocationStates 由执行状态权威实现，用于确认 invocation 已终结。
type InvocationStates interface {
	IsTerminal(ctx context.Context, invocationID string) (bool, error)
}

// Config 配置 Store。Root 是角色记忆专用的权威根，不接受客户端路径。
// GroupAuthorizer 是显式群受众证明；缺失时仍在存储前拒绝全部群范围。
type GroupAuthorizer interface {
	AuthorizeGroupRoleMemory(context.Context, identity.Principal, Action, Scope) error
}

type Config struct {
	Groups               GroupAuthorizer
	Backend              projectmemory.Backend
	Records              projectmemory.Backend
	Authorizer           Authorizer
	Invocations          InvocationStates
	InvocationAuthorizer InvocationAuthorizer
	Now                  func() time.Time
}
type Store struct {
	backend              projectmemory.Backend
	settings             projectmemory.Backend
	records              projectmemory.Backend
	authorizer           Authorizer
	groups               GroupAuthorizer
	invocations          InvocationStates
	invocationAuthorizer InvocationAuthorizer
	now                  func() time.Time
}

// InvocationAuthorizationConfigured 报告是否已配置调用级授权端口，供 C1b 接线断言。
func (s *Store) InvocationAuthorizationConfigured() bool { return s.invocationAuthorizer != nil }

// Open 打开（必要时创建）权威根下的条目库与快照库。
// 缺少 Authorizer 时拒绝构造，避免默认放行。
func Open(config Config) (*Store, error) {
	if config.Authorizer == nil || config.Backend == nil || config.Records == nil {
		return nil, ErrInvalid
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Store{backend: config.Backend, settings: config.Records, records: config.Records, authorizer: config.Authorizer, groups: config.Groups, invocations: config.Invocations, invocationAuthorizer: config.InvocationAuthorizer, now: now}, nil
}

// PutRequest 是一次用户显式写入。ExpectedRevision 为 0 表示新建；更新必须带当前 revision。
type PutRequest struct {
	Scope            Scope
	EntryID          string
	Title            string
	Content          string
	Disabled         bool
	ExpectedRevision uint64
	IdempotencyKey   string
	Origin           WriteOrigin
}

// DeleteRequest 写墓碑。同一稳定 EntryID 删除后不可被后台重试复活。
type DeleteRequest struct {
	Scope            Scope
	EntryID          string
	ExpectedRevision uint64
	IdempotencyKey   string
	Origin           WriteOrigin
}

// Put 新建或按 CAS 更新一条记忆。
//
// input：active Principal（须等于 Scope.Audience）、user 受众 Scope、OriginUser。
// output：写入后的 Entry；revision 冲突/幂等键复用不同内容/墓碑复活返回 ErrConflict；
// 模型来源、group/未知受众、当前授权拒绝均返回 ErrForbidden 且未触碰存储。
func (s *Store) Put(ctx context.Context, principal identity.Principal, request PutRequest) (Entry, error) {
	if err := s.admitWrite(ctx, principal, request.Scope, request.Origin, request.EntryID, request.IdempotencyKey); err != nil {
		return Entry{}, err
	}
	title, content, err := normalizeText(request.Title, request.Content)
	if err != nil {
		return Entry{}, err
	}
	storage, err := s.prepare(ctx, principal, ActionWrite, request.Scope)
	if err != nil {
		return Entry{}, err
	}
	saved, err := s.backend.ApplyProjectMemory(ctx, projectmemory.Command{
		Operation:        "project.memory.upsert",
		Scope:            storage,
		Memory:           api.ProjectMemory{ID: request.EntryID, ProjectID: storage.ProjectID, Title: title, Content: content, Disabled: request.Disabled},
		ExpectedRevision: request.ExpectedRevision,
		IdempotencyKey:   request.IdempotencyKey,
	})
	if err != nil {
		return Entry{}, mapBackendError(err)
	}
	return projectEntry(request.Scope, storage, saved)
}

// Delete 以 CAS 写入墓碑。语义与授权规则同 Put。
func (s *Store) Delete(ctx context.Context, principal identity.Principal, request DeleteRequest) (Entry, error) {
	if err := s.admitWrite(ctx, principal, request.Scope, request.Origin, request.EntryID, request.IdempotencyKey); err != nil {
		return Entry{}, err
	}
	if request.ExpectedRevision == 0 {
		return Entry{}, fmt.Errorf("%w: expected revision is required", ErrInvalid)
	}
	storage, err := s.prepare(ctx, principal, ActionWrite, request.Scope)
	if err != nil {
		return Entry{}, err
	}
	saved, err := s.backend.ApplyProjectMemory(ctx, projectmemory.Command{
		Operation:        "project.memory.delete",
		Scope:            storage,
		Memory:           api.ProjectMemory{ID: request.EntryID, ProjectID: storage.ProjectID},
		ExpectedRevision: request.ExpectedRevision,
		IdempotencyKey:   request.IdempotencyKey,
	})
	if err != nil {
		return Entry{}, mapBackendError(err)
	}
	return projectEntry(request.Scope, storage, saved)
}

// List 返回 Scope 内未删除的条目（按 ID 升序）；includeDisabled 为 false 时排除已禁用条目。
// 读取前先做当前授权，被拒绝时不访问存储、不返回任何条目。
func (s *Store) List(ctx context.Context, principal identity.Principal, scope Scope, includeDisabled bool) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	owner, err := admitPrincipal(principal)
	if err != nil {
		return nil, err
	}
	if err = scope.validateFor(owner, s.groups != nil); err != nil {
		return nil, err
	}
	if _, err = s.prepare(ctx, principal, ActionRead, scope); err != nil {
		return nil, err
	}
	return s.list(ctx, scope, includeDisabled)
}

// admitWrite 完成写入的无 I/O 校验：主体、来源、Scope 与标识符。
func (s *Store) admitWrite(ctx context.Context, principal identity.Principal, scope Scope, origin WriteOrigin, entryID, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	owner, err := admitPrincipal(principal)
	if err != nil {
		return err
	}
	if err = scope.validateFor(owner, s.groups != nil); err != nil {
		return err
	}
	if err = origin.permits(scope.Kind); err != nil {
		return err
	}
	if !validEntryID(entryID) || !validIdentifier(key) {
		return fmt.Errorf("%w: entry id or idempotency key", ErrInvalid)
	}
	return nil
}

// prepare 在访问存储前完成当前授权与已存在路径的 symlink 检查，返回存储槽位。
func (s *Store) prepare(ctx context.Context, principal identity.Principal, action Action, scope Scope) (projectmemory.Scope, error) {
	if err := s.authorize(ctx, principal, action, scope); err != nil {
		return projectmemory.Scope{}, err
	}
	storage := scope.storage()
	return storage, nil
}

// authorize 每次都向端口询问当前授权；拒绝与依赖故障都失败关闭。
func (s *Store) authorize(ctx context.Context, principal identity.Principal, action Action, scope Scope) error {
	if scope.Audience.Kind == AudienceGroup {
		if s.groups == nil {
			return ErrForbidden
		}
		if err := s.groups.AuthorizeGroupRoleMemory(ctx, principal, action, scope); err != nil {
			return err
		}
	}
	err := s.authorizer.AuthorizeRoleMemory(ctx, principal, action, scope)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrForbidden):
		return fmt.Errorf("%w: %s is not authorized", ErrForbidden, action)
	default:
		return fmt.Errorf("%w: authorization dependency failed: %w", ErrUnavailable, err)
	}
}

// list 读取已授权 Scope 的条目；调用方负责先授权。
func (s *Store) list(ctx context.Context, scope Scope, includeDisabled bool) ([]Entry, error) {
	storage := scope.storage()
	items, err := s.backend.ListProjectMemories(ctx, storage, includeDisabled)
	if err != nil {
		return nil, mapBackendError(err)
	}
	entries := make([]Entry, 0, len(items))
	for _, item := range items {
		entry, err := projectEntry(scope, storage, item)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return entries, nil
}

func projectEntry(scope Scope, storage projectmemory.Scope, memory api.ProjectMemory) (Entry, error) {
	if memory.ProjectID != storage.ProjectID || !validEntryID(memory.ID) {
		return Entry{}, fmt.Errorf("%w: backend returned an entry outside the requested scope", ErrUnavailable)
	}
	return Entry{ID: memory.ID, Scope: scope, Title: memory.Title, Content: memory.Content, Revision: memory.Revision, Disabled: memory.Disabled, Deleted: memory.DeletedAt != nil, SourceConversationID: memory.SourceConversationID, SourceTurnID: memory.SourceTurnID, CreatedAt: memory.CreatedAt, UpdatedAt: memory.UpdatedAt}, nil
}

// mapBackendError 把 记忆后端错误映射为本包语义。输入已在入口校验，
// 因此后端返回 ErrInvalid 只可能是存储状态损坏，按不可用失败关闭。
func mapBackendError(err error) error {
	switch {
	case errors.Is(err, projectmemory.ErrConflict):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	case errors.Is(err, projectmemory.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
}
