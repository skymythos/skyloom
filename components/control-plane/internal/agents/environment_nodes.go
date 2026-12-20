package agentsservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type vaultEnvironmentResolver interface {
	ResolveEnvironmentValuesWithVault(context.Context, iam.Principal, string, []string) (map[string]string, []environmentconfig.VaultBinding, []string, error)
}

// admitEnvironments 冻结 Run 用到的全部环境快照。按 EnvironmentIDs(def) 逐个准入，
// 结果按环境 ID 返回；默认环境的快照同时作为 Run.Environment 返回。
// 定义和节点都没有环境时，只有不需要环境的定义可以准入。
func (s *Service) admitEnvironments(ctx context.Context, p iam.Principal, def automation.Definition) (*automation.RunEnvironment, map[string]automation.RunEnvironment, error) {
	if err := requireEnvironment(nodesUsing(def, "")); err != nil {
		return nil, nil, err
	}
	ids := automation.EnvironmentIDs(def)
	if len(ids) == 0 {
		return nil, nil, nil
	}
	snapshots := make(map[string]automation.RunEnvironment, len(ids))
	for _, id := range ids {
		snapshot, err := s.admitOne(ctx, p, def, id, nodesUsing(def, id))
		if err != nil {
			return nil, nil, err
		}
		snapshots[id] = *snapshot
	}
	var defaultSnapshot *automation.RunEnvironment
	if snapshot, ok := snapshots[def.EnvironmentID]; ok {
		defaultSnapshot = &snapshot
	}
	return defaultSnapshot, snapshots, nil
}

// requireEnvironment 拒绝没有环境却需要环境的第一个节点，并指出这个节点。
func requireEnvironment(nodes []automation.Node) error {
	for _, node := range nodes {
		if nodeNeedsEnvironment(node) {
			return refuse(CodeEnvironmentRequired, node.ID, "")
		}
	}
	return nil
}

// nodesUsing 返回实际环境为 environmentID 的节点；空 ID 返回没有环境的节点。
func nodesUsing(def automation.Definition, environmentID string) []automation.Node {
	nodes := []automation.Node{}
	for _, node := range def.Graph.WorkNodes {
		if automation.EffectiveEnvironmentID(def, node) == environmentID {
			nodes = append(nodes, node)
		}
	}
	return nodes
}

// nodeEnvironment 是一个节点和它在 Run 中冻结的环境快照。快照为 nil 表示节点没有环境。
type nodeEnvironment struct {
	node     automation.Node
	snapshot *automation.RunEnvironment
}

// nodeEnvironments 按节点实际环境 ID 读取 Run 冻结的精确快照。
func nodeEnvironments(run automation.Run, def automation.Definition) ([]nodeEnvironment, error) {
	nodes := make([]nodeEnvironment, 0, len(def.Graph.WorkNodes))
	for _, node := range def.Graph.WorkNodes {
		id := automation.EffectiveEnvironmentID(def, node)
		snapshot := run.EnvironmentSnapshot(id)
		if snapshot != nil && snapshot.EnvironmentID != id {
			return nil, refuse(CodeEnvironmentScope, node.ID, snapshot.EnvironmentID)
		}
		if snapshot == nil && nodeNeedsEnvironment(node) {
			return nil, refuse(CodeEnvironmentRequired, node.ID, "")
		}
		nodes = append(nodes, nodeEnvironment{node: node, snapshot: snapshot})
	}
	return nodes, nil
}

// Materialize 在派发前为每个节点准备执行材料：节点选择的 Skill 和 CLI 成为要下载安装的包，
// MCP 按节点自己的环境渲染出地址和请求头，valueFromEnvironment 读取环境的值。
// 包的名称和摘要取自 revision 冻结的锁。返回值都不持久化；Run 只保存不含值的快照。
func (s *Service) Materialize(ctx context.Context, run automation.Run, revision automation.Revision) ([]automation.NodeMaterialization, error) {
	def := revision.Definition
	nodes, err := nodeEnvironments(run, def)
	if err != nil || !slices.ContainsFunc(nodes, func(n nodeEnvironment) bool { return n.snapshot != nil }) {
		return nil, err
	}
	p, err := s.runPrincipal(ctx, run)
	if err != nil {
		return nil, err
	}
	values, vaultBindings, err := s.environmentValuesWithVault(ctx, p, def.WorkspaceID, nodes)
	if err != nil {
		return nil, err
	}
	m := materializer{service: s, principal: p, run: run, values: values, vaultBindings: vaultBindings, locks: lockIndex(revision), endpoints: map[string]automation.MCPEndpoint{}}
	result := []automation.NodeMaterialization{}
	for _, n := range nodes {
		materialization, ok, nodeErr := m.node(ctx, n)
		if nodeErr != nil {
			return nil, nodeErr
		}
		if ok {
			result = append(result, materialization)
		}
	}
	return result, nil
}

// lockIndex 按引用文本索引 revision 冻结的能力锁。
func lockIndex(revision automation.Revision) map[string]automation.Capability {
	locks := map[string]automation.Capability{}
	for _, lock := range frozenCapabilityLocks(revision) {
		locks[lock.Ref] = lock
	}
	return locks
}

// runPrincipal 重新读取执行主体的身份，环境的值和 MCP 凭据按这个身份渲染。
func (s *Service) runPrincipal(ctx context.Context, run automation.Run) (iam.Principal, error) {
	if s.Environments == nil || s.Principals == nil {
		return iam.Principal{}, ErrUnavailable
	}
	owner := run.RunAs
	if owner == "" {
		return iam.Principal{}, ErrForbidden
	}
	p, err := s.Principals(ctx, owner)
	if errors.Is(err, iam.ErrAuthenticationFailed) {
		return p, refuse(CodeEnvironmentForbidden, "", run.RunAs)
	}
	if err != nil {
		return p, ErrUnavailable
	}
	if !allowed(p, run.WorkspaceID, true) {
		return p, ErrForbidden
	}
	return p, nil
}

// environmentValuesWithVault 按环境读取节点要用的普通值与 Vault 受管密钥引用。
func (s *Service) environmentValuesWithVault(
	ctx context.Context,
	p iam.Principal,
	workspaceID string,
	nodes []nodeEnvironment,
) (map[string]map[string]string, map[string]map[string]environmentconfig.VaultBinding, error) {
	byEnvironment := groupNodesByEnvironment(nodes)
	values := map[string]map[string]string{}
	vaults := map[string]map[string]environmentconfig.VaultBinding{}
	vaultResolver, hasVault := s.Environments.(vaultEnvironmentResolver)
	for _, id := range slices.Sorted(maps.Keys(byEnvironment)) {
		resolved, envVaults, err := s.resolveEnvironmentGroupValues(ctx, p, workspaceID, id, byEnvironment[id], vaultResolver, hasVault)
		if err != nil {
			return nil, nil, err
		}
		if resolved != nil {
			values[id] = resolved
		}
		if len(envVaults) > 0 {
			vaults[id] = envVaults
		}
	}
	return values, vaults, nil
}

func groupNodesByEnvironment(nodes []nodeEnvironment) map[string][]automation.Node {
	grouped := map[string][]automation.Node{}
	for _, n := range nodes {
		if n.snapshot != nil {
			grouped[n.snapshot.EnvironmentID] = append(grouped[n.snapshot.EnvironmentID], n.node)
		}
	}
	return grouped
}

func (s *Service) resolveEnvironmentGroupValues(
	ctx context.Context,
	p iam.Principal,
	workspaceID, id string,
	envNodes []automation.Node,
	vaultResolver vaultEnvironmentResolver,
	hasVault bool,
) (map[string]string, map[string]environmentconfig.VaultBinding, error) {
	environment, err := s.Environments.ResolveEnvironmentCapabilities(ctx, p, id)
	if err != nil {
		return nil, nil, environmentFailure(err, id)
	}
	if err := environmentOwner(workspaceID, environment); err != nil {
		return nil, nil, err
	}
	keys := environmentValueKeys(envNodes)
	if len(keys) == 0 {
		return nil, nil, nil
	}
	resolved, envVaults, missing, err := s.resolveSingleEnvironmentValues(ctx, p, id, keys, vaultResolver, hasVault)
	if err != nil {
		return nil, nil, environmentFailure(err, id)
	}
	if len(missing) > 0 {
		return nil, nil, refuse(CodeEnvironmentValueMissing, "", strings.Join(missing, ","))
	}
	return resolved, envVaults, nil
}

func (s *Service) resolveSingleEnvironmentValues(
	ctx context.Context,
	p iam.Principal,
	id string,
	keys []string,
	vaultResolver vaultEnvironmentResolver,
	hasVault bool,
) (map[string]string, map[string]environmentconfig.VaultBinding, []string, error) {
	if !hasVault {
		resolved, missing, err := s.Environments.ResolveEnvironmentValues(ctx, p, id, keys)
		return resolved, nil, missing, err
	}
	resolved, bindings, missing, err := vaultResolver.ResolveEnvironmentValuesWithVault(ctx, p, id, keys)
	if err != nil || len(bindings) == 0 {
		return resolved, nil, missing, err
	}
	indexed := make(map[string]environmentconfig.VaultBinding, len(bindings))
	for _, b := range bindings {
		indexed[b.Key] = b
	}
	return resolved, indexed, missing, nil
}

// materializer 保存一次 Materialize 的共享状态。locks 是 revision 冻结的能力锁，
// endpoints 按环境和能力缓存已渲染的 MCP。
type materializer struct {
	service       *Service
	principal     iam.Principal
	run           automation.Run
	values        map[string]map[string]string
	vaultBindings map[string]map[string]environmentconfig.VaultBinding
	locks         map[string]automation.Capability
	endpoints     map[string]automation.MCPEndpoint
}

// node 为一个节点准备执行材料。节点没有环境，或既不选择能力也不读值时返回 false。
func (m materializer) node(ctx context.Context, n nodeEnvironment) (automation.NodeMaterialization, bool, error) {
	if n.snapshot == nil {
		return automation.NodeMaterialization{}, false, nil
	}
	nodeValues, vaultSecrets, err := nodeEnvironmentValuesAndVault(n.node, m.values[n.snapshot.EnvironmentID], m.vaultBindings[n.snapshot.EnvironmentID])
	if err != nil {
		return automation.NodeMaterialization{}, false, err
	}
	materialization := automation.NodeMaterialization{NodeID: n.node.ID}
	if len(nodeValues) > 0 {
		materialization.Values = nodeValues
	}
	if len(vaultSecrets) > 0 {
		materialization.VaultSecrets = vaultSecrets
	}
	for _, raw := range n.node.Capabilities {
		if err = m.capability(ctx, n, raw, &materialization); err != nil {
			return automation.NodeMaterialization{}, false, err
		}
	}
	return materialization, len(nodeValues) > 0 || len(vaultSecrets) > 0 || len(n.node.Capabilities) > 0, nil
}

// capability 把节点选择的一个能力加入执行材料：Skill 和 CLI 成为包，MCP 渲染为服务地址。
func (m materializer) capability(ctx context.Context, n nodeEnvironment, raw string, out *automation.NodeMaterialization) error {
	lock, ok := m.locks[raw]
	ref, err := automation.ParseCapabilityRef(raw)
	if !ok || err != nil || lock.Name == "" {
		return refuse(CodeCapabilityUnresolved, n.node.ID, raw)
	}
	if ref.Package() {
		out.Packages = append(out.Packages, automation.CapabilityPackage{Kind: ref.Kind, Ref: raw, Name: lock.Name, Digest: lock.SHA256})
		return nil
	}
	capability := automation.EnvironmentCapability{Kind: ref.Kind, Name: lock.Name, Ref: raw, Digest: lock.SHA256, WorkspaceID: m.run.WorkspaceID}
	var allowedTools []string
	if configured, exists := n.node.MCPAllowedTools[raw]; exists {
		allowedTools = make([]string, len(configured))
		copy(allowedTools, configured)
	}
	endpoint, err := m.endpoint(ctx, n.snapshot.EnvironmentID, capability, allowedTools, n.node.MCPToolPolicies[raw])
	if err != nil {
		return err
	}
	out.MCPEndpoints = append(out.MCPEndpoints, endpoint)
	return nil
}

// endpoint 渲染一个 MCP 能力；同一 Run 中同一环境、同一能力及相同工具白名单作用域只渲染一次。
func (m materializer) endpoint(ctx context.Context, environmentID string, capability automation.EnvironmentCapability, allowedTools []string, policies map[string]string) (automation.MCPEndpoint, error) {
	encoded, err := json.Marshal(policies)
	if err != nil {
		return automation.MCPEndpoint{}, err
	}
	key := environmentID + "\x00" + capability.Ref + "\x00" + allowedToolsScopeTag(allowedTools) + "\x00" + string(encoded)
	if endpoint, ok := m.endpoints[key]; ok {
		return endpoint, nil
	}
	endpoint, err := m.service.renderMCPWithScope(ctx, m.principal, m.run, environmentID, capability, allowedTools, policies)
	if err == nil {
		m.endpoints[key] = endpoint
	}
	return endpoint, err
}

// nodeEnvironmentValues 按节点的变量名取出它读取的环境值。
func nodeEnvironmentValues(node automation.Node, values map[string]string) (map[string]string, error) {
	nodeValues, _, err := nodeEnvironmentValuesAndVault(node, values, nil)
	return nodeValues, err
}

func nodeEnvironmentValuesAndVault(
	node automation.Node,
	values map[string]string,
	vaults map[string]environmentconfig.VaultBinding,
) (map[string]string, []automation.VaultSecretBinding, error) {
	nodeValues := map[string]string{}
	var vaultSecrets []automation.VaultSecretBinding
	for _, variable := range node.Environment {
		if variable.ValueFromEnvironment == "" {
			continue
		}
		if vb, ok := vaults[variable.ValueFromEnvironment]; ok {
			vaultSecrets = append(vaultSecrets, automation.VaultSecretBinding{
				EnvName:      variable.Name,
				EntryID:      vb.EntryID,
				OrgID:        vb.Scope.OrgID,
				WorkspaceID:  vb.Scope.WorkspaceID,
				OwnerID:      vb.Scope.OwnerID,
				Purpose:      vb.Scope.Purpose,
				AllowedHosts: slices.Clone(vb.AllowedHosts),
			})
			continue
		}
		value, ok := values[variable.ValueFromEnvironment]
		if !ok {
			return nil, nil, refuse(CodeEnvironmentValueMissing, node.ID, variable.ValueFromEnvironment)
		}
		nodeValues[variable.Name] = value
	}
	return nodeValues, vaultSecrets, nil
}

// mcpUseID 按 Run、环境与能力引用隔离渲染快照，不回补旧环境使用 ID。
func mcpUseID(run automation.Run, environmentID, ref string) string {
	return "automation-run:" + run.ID + ":" + environmentID + ":" + ref
}

func mcpUseIDScoped(run automation.Run, environmentID, ref string, allowedTools []string) string {
	base := mcpUseID(run, environmentID, ref)
	tag := allowedToolsScopeTag(allowedTools)
	if tag == "" {
		return base
	}
	return base + "#" + tag
}

func allowedToolsScopeTag(allowedTools []string) string {
	if allowedTools == nil {
		return ""
	}
	sorted := make([]string, len(allowedTools))
	copy(sorted, allowedTools)
	slices.Sort(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\x00")))
	return "tools:" + hex.EncodeToString(sum[:8])
}

// executeRequest 构造派发或恢复用的执行请求，原样带上 Run 冻结的全部环境快照。
func executeRequest(run automation.Run, revision automation.Revision, nodes []automation.NodeMaterialization) automation.ExecuteRequest {
	return automation.ExecuteRequest{Targets: run.Targets, RunID: run.ID, RunAs: run.RunAs, Revision: revision, Inputs: run.Inputs, UserMessage: run.UserMessage, Environment: run.Environment, Environments: run.Environments, Nodes: nodes}
}
