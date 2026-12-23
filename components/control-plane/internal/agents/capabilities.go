package agentsservice

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 能力的拒绝码。HTTP 层把它们原样作为错误码返回。
const (
	// CodeCapabilityPlatformMismatch 表示 CLI 包的平台与工作区 Worker 的平台不同。
	CodeCapabilityPlatformMismatch = "capability.platform_mismatch"
	// CodeCapabilityDuplicateName 表示一个步骤选择了两个同名的 Skill 包或两个同名的 CLI 包。
	// 同类型的包按名称安装，同名会互相覆盖。
	CodeCapabilityDuplicateName = "capability.duplicate_name"
)

// CapabilityCatalog 在 Marketplace 中解析能力引用。它与环境配置使用同一个端口，
// bootstrap 用一个适配器同时提供给两者。
type CapabilityCatalog = environmentconfig.CapabilityCatalog

// ResolvedCapability 是 CapabilityCatalog 的解析结果。
type ResolvedCapability = environmentconfig.ResolvedCapability

// workerInfoReader 由能报告执行平台的 Worker 实现。
type workerInfoReader interface {
	Info(ctx context.Context, workspace string) (automation.WorkerInfo, error)
}

// checkLocks 是 Check 的锁定步骤：拒绝已停用的字段，按调用方检查模型等外部引用，
// 再从 Marketplace 锁定 Agent 所需能力。
func (s *Service) checkLocks(ctx context.Context, p iam.Principal, def automation.Definition) ([]automation.Capability, error) {
	locks, err := s.Resolve(iam.WithPrincipal(ctx, p), p, def)
	if err != nil {
		return nil, err
	}
	capabilities, err := s.lockCapabilities(ctx, p, def)
	if err != nil {
		return nil, err
	}
	locks = append(locks, capabilities...)
	if err := verifyAgentCapabilities(def, locks); err != nil {
		return nil, err
	}
	return locks, nil
}

// capabilityLocker 在发布时从 Marketplace 锁定能力，环境只提供配置值。
type capabilityLocker struct {
	service   *Service
	principal iam.Principal
	def       automation.Definition
	platform  string
	locks     []automation.Capability
	seen      map[string]bool
}

// lockCapabilities 返回定义中全部能力引用的锁。
func (s *Service) lockCapabilities(ctx context.Context, p iam.Principal, def automation.Definition) ([]automation.Capability, error) {
	l := &capabilityLocker{service: s, principal: p, def: def, seen: map[string]bool{}}
	for _, node := range def.Graph.WorkNodes {
		installed := map[string]string{}
		for _, raw := range node.Capabilities {
			if err := l.lock(ctx, node, raw, installed); err != nil {
				return nil, err
			}
		}
	}
	return l.locks, nil
}

// lock 锁定一个步骤的一个能力引用。installed 记录这个步骤已选择的包：键是类型和名称，值是引用。
func (l *capabilityLocker) lock(ctx context.Context, node automation.Node, raw string, installed map[string]string) error {
	entry, err := l.entry(ctx, node, raw)
	if err != nil {
		return err
	}
	if err = claimInstallName(node, entry, installed); err != nil {
		return err
	}
	if err = l.checkPlatform(ctx, node, entry); err != nil {
		return err
	}
	key := entry.Kind + ":" + entry.Ref
	if !l.seen[key] {
		l.seen[key] = true
		l.locks = append(l.locks, automation.Capability{Kind: entry.Kind, Ref: entry.Ref, SHA256: entry.Digest, Name: entry.Name})
	}
	return nil
}

// claimInstallName 拒绝一个步骤中两个同类型、同名称但引用不同的包。
// Skill 按名称安装到 Skill 目录，CLI 按名称记录日志和链接命令，同名会让一个包覆盖另一个。
func claimInstallName(node automation.Node, entry environmentconfig.Capability, installed map[string]string) error {
	if entry.Kind != environmentconfig.CapabilityKindSkill && entry.Kind != environmentconfig.CapabilityKindCLI {
		return nil
	}
	key := entry.Kind + ":" + entry.Name
	if ref, ok := installed[key]; ok && ref != entry.Ref {
		return refuse(CodeCapabilityDuplicateName, node.ID, ref+" and "+entry.Ref+" both install "+entry.Kind+" "+entry.Name)
	}
	installed[key] = entry.Ref
	return nil
}

// entry 按流程工作区解析能力；可见性、版本、名称和摘要由 Marketplace 确认。
func (l *capabilityLocker) entry(ctx context.Context, node automation.Node, raw string) (environmentconfig.Capability, error) {
	ref, err := automation.ParseCapabilityRef(raw)
	if err != nil {
		return environmentconfig.Capability{}, refuse(CodeCapabilityUnresolved, node.ID, raw)
	}
	if l.service.Capabilities == nil {
		return environmentconfig.Capability{}, ErrUnavailable
	}
	resolved, err := l.service.Capabilities.ResolveCapability(ctx, l.principal, l.def.WorkspaceID, ref)
	if err != nil {
		switch {
		case errors.Is(err, environmentconfig.ErrForbidden):
			return environmentconfig.Capability{}, ErrForbidden
		case errors.Is(err, environmentconfig.ErrInvalid), errors.Is(err, environmentconfig.ErrNotFound):
			return environmentconfig.Capability{}, refuse(CodeCapabilityUnresolved, node.ID, raw)
		default:
			return environmentconfig.Capability{}, ErrUnavailable
		}
	}
	return environmentconfig.Capability{Kind: ref.Kind, Name: resolved.Name, Ref: raw, Digest: resolved.Digest, Platform: resolved.Platform, WorkspaceID: l.def.WorkspaceID}, nil
}

// checkPlatform 确认 CLI 包可以在工作区的 Worker 上运行。平台 any 总是通过。
func (l *capabilityLocker) checkPlatform(ctx context.Context, node automation.Node, entry environmentconfig.Capability) error {
	if entry.Kind != environmentconfig.CapabilityKindCLI || entry.Platform == environmentconfig.PlatformAny {
		return nil
	}
	platform, err := l.workerPlatform(ctx)
	if err != nil {
		return err
	}
	if platform != entry.Platform {
		return refuse(CodeCapabilityPlatformMismatch, node.ID, entry.Ref+" requires "+entry.Platform+", the Worker runs "+platform)
	}
	return nil
}

// workerPlatform 读取工作区 Worker 的平台。Worker 不能报告平台时返回 ErrUnavailable。
func (l *capabilityLocker) workerPlatform(ctx context.Context) (string, error) {
	if l.platform != "" {
		return l.platform, nil
	}
	reader, ok := l.service.Workers.(workerInfoReader)
	if !ok {
		return "", ErrUnavailable
	}
	info, err := reader.Info(ctx, l.def.WorkspaceID)
	if err != nil || info.Platform == "" {
		return "", ErrUnavailable
	}
	l.platform = info.Platform
	return l.platform, nil
}

// frozenCapabilityLocks 返回 revision 中步骤能力引用的锁。运行时按这些锁复核摘要，
// 不再读取环境，所以环境升级能力版本后，已发布的编排仍使用冻结的摘要。
func frozenCapabilityLocks(revision automation.Revision) []automation.Capability {
	selected := map[string]bool{}
	for _, node := range revision.Definition.Graph.WorkNodes {
		for _, raw := range node.Capabilities {
			ref, err := automation.ParseCapabilityRef(raw)
			if err == nil {
				selected[ref.Kind+":"+raw] = true
			}
		}
	}
	locks := []automation.Capability{}
	for _, lock := range revision.Capabilities {
		if selected[lock.Kind+":"+lock.Ref] {
			locks = append(locks, lock)
		}
	}
	return locks
}
