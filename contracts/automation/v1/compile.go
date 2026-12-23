package automation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,99}$`)
var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,199}$`)

// environmentValueKey matches one Environment platform value key, the same
// shape environmentconfig accepts when the value is saved.
var environmentValueKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)
var capabilityRef = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}@[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)

func ValidateGraph(g Graph) ([]string, error) {
	if len(g.WorkNodes) == 0 || len(g.WorkNodes) > 64 || len(g.Edges) > 512 {
		return nil, fmt.Errorf("invalid Automation graph shape")
	}
	nodes := map[string]Node{}
	parents := map[string][]string{}
	counts := map[string]int{}
	for _, node := range g.WorkNodes {
		if _, err := SelectedLarkCLIConnection(node); err != nil {
			return nil, err
		}
		if _, exists := nodes[node.ID]; exists || !identifier.MatchString(node.ID) {
			return nil, fmt.Errorf("invalid or duplicate WorkNode %q", node.ID)
		}
		if strings.TrimSpace(node.Prompt) == "" || len(node.Prompt) > 128<<10 || strings.TrimSpace(node.Model) == "" || (node.ModelMode != "fixed" && node.ModelMode != "pool") || (node.ModelMode == "pool" && (node.FallbackModel == "" || node.FallbackModel == node.Model)) {
			return nil, fmt.Errorf("WorkNode %q requires prompt and precise model policy", node.ID)
		}
		duration, err := time.ParseDuration(node.Timeout)
		if err != nil || duration <= 0 || duration > time.Hour {
			return nil, fmt.Errorf("WorkNode %q timeout must be within one hour", node.ID)
		}
		retries, err := strconv.Atoi(node.Retries)
		if err != nil || retries < 0 || retries > 3 {
			return nil, fmt.Errorf("WorkNode %q retries must be 0–3", node.ID)
		}
		if err := validateFields(node.Inputs); err != nil {
			return nil, fmt.Errorf("WorkNode %q inputs: %w", node.ID, err)
		}
		if err := validateFields(node.Outputs); err != nil {
			return nil, fmt.Errorf("WorkNode %q outputs: %w", node.ID, err)
		}
		if err := validateNodeRuntime(node); err != nil {
			return nil, fmt.Errorf("WorkNode %q: %w", node.ID, err)
		}
		if err := validateNodeCapabilities(node); err != nil {
			return nil, err
		}
		nodes[node.ID] = node
		counts[node.ID] = 0
	}
	seenEdges := map[Edge]bool{}
	for _, edge := range g.Edges {
		_, s := nodes[edge.Source]
		_, t := nodes[edge.Target]
		if !s || !t || edge.Source == edge.Target || seenEdges[edge] {
			return nil, fmt.Errorf("invalid or duplicate DAG edge")
		}
		seenEdges[edge] = true
		parents[edge.Target] = append(parents[edge.Target], edge.Source)
		counts[edge.Target]++
	}
	var order []string
	for len(order) < len(nodes) {
		ready := []string{}
		for id, count := range counts {
			if count == 0 {
				ready = append(ready, id)
			}
		}
		sort.Strings(ready)
		if len(ready) == 0 {
			return nil, fmt.Errorf("Automation DAG contains a cycle")
		}
		for _, id := range ready {
			order = append(order, id)
			delete(counts, id)
			for _, edge := range g.Edges {
				if edge.Source == id {
					counts[edge.Target]--
				}
			}
		}
	}
	parameters := map[string]Field{}
	for _, node := range g.WorkNodes {
		upstream := map[string]bool{}
		queue := append([]string{}, parents[node.ID]...)
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if upstream[id] {
				continue
			}
			upstream[id] = true
			queue = append(queue, parents[id]...)
		}
		for _, input := range node.Inputs {
			source := input.Source
			if source == "" {
				source = "task:" + input.Name
			}
			parts := strings.Split(source, ":")
			if len(parts) == 2 && parts[0] == "task" && identifier.MatchString(parts[1]) {
				if prior, ok := parameters[parts[1]]; ok && prior.Type != input.Type {
					return nil, fmt.Errorf("incompatible task parameter %q", parts[1])
				}
				parameters[parts[1]] = input
				continue
			}
			if len(parts) != 3 || parts[0] != "worknode" || !upstream[parts[1]] {
				return nil, fmt.Errorf("WorkNode %q input %q has unreachable source", node.ID, input.Name)
			}
			found := false
			for _, output := range EffectiveOutputs(nodes[parts[1]]) {
				if output.Name == parts[2] {
					found = true
					if output.Type != input.Type || (input.Required && !output.Required) {
						return nil, fmt.Errorf("WorkNode %q input %q has incompatible source type or requirement", node.ID, input.Name)
					}
				}
			}
			if !found {
				return nil, fmt.Errorf("WorkNode %q input %q references undeclared output", node.ID, input.Name)
			}
		}
	}
	return order, nil
}
func validateFields(fields []Field) error {
	if len(fields) > 100 {
		return fmt.Errorf("at most 100 fields are allowed")
	}
	seen := map[string]bool{}
	for _, f := range fields {
		if !identifier.MatchString(f.Name) || seen[f.Name] {
			return fmt.Errorf("invalid or duplicate field name")
		}
		seen[f.Name] = true
		switch f.Type {
		case "string", "string[]", "number", "boolean", "object", "file[]":
		default:
			return fmt.Errorf("unsupported field type %q", f.Type)
		}
	}
	return nil
}
func ValidateEnvironment(vars []EnvironmentVariable) error {
	if len(vars) > 100 {
		return fmt.Errorf("at most 100 environment variables are allowed")
	}
	seen := map[string]bool{}
	for _, v := range vars {
		references := 0
		if v.Value != "" {
			references++
		}
		if v.ValueFromSystemEnv != "" {
			references++
		}
		if v.ValueFromEnvironment != "" {
			references++
		}
		if !environmentName.MatchString(v.Name) || strings.HasPrefix(v.Name, "FUSION_") || seen[v.Name] || len(v.Value) > 32768 || strings.ContainsRune(v.Value, '\x00') || references > 1 || (v.ValueFromSystemEnv != "" && !environmentName.MatchString(v.ValueFromSystemEnv)) || (v.ValueFromEnvironment != "" && !environmentValueKey.MatchString(v.ValueFromEnvironment)) {
			return fmt.Errorf("invalid, reserved or duplicate environment variable %q", v.Name)
		}
		seen[v.Name] = true
	}
	return nil
}

// validateDefinitionHeader 检查 Definition 的身份、执行类、触发方式与运行策略。
func validateDefinitionHeader(def Definition) error {
	if err := ValidateRepositories(def); err != nil {
		return err
	}
	if !identifier.MatchString(def.ID) || def.WorkspaceID == "" || strings.TrimSpace(def.Name) == "" || def.Revision == 0 {
		return fmt.Errorf("definition identity and revision are required")
	}
	if def.ExecutionClass != "job" {
		return fmt.Errorf("resident Service publication requires a separate lifecycle controller")
	}
	if def.Activation != "manual" && def.Activation != "event" {
		return fmt.Errorf("invalid activation")
	}
	if err := validatePolicy(def.Policy); err != nil {
		return err
	}
	if err := ValidateTrigger(def.Trigger); err != nil {
		return err
	}
	return validateDeliverTarget(def.DeliverTo)
}
func Freeze(def Definition, capabilities []Capability) (Revision, error) {
	if def.AuthoringVersion != 0 {
		return Revision{}, fmt.Errorf("unsupported legacy authoring version")
	}
	for _, node := range def.Graph.WorkNodes {
		if node.ManagedAgentRef != nil || node.hasManagedExecution() {
			return Revision{}, fmt.Errorf("legacy revision contains a managed agent binding")
		}
	}
	return freeze(def, nil, capabilities, Version)
}

func freeze(def Definition, author *Definition, capabilities []Capability, schema string) (Revision, error) {
	if err := validateFrozenDefinition(def); err != nil {
		return Revision{}, err
	}
	frozen, err := cloneFrozenDefinition(def)
	if err != nil {
		return Revision{}, err
	}
	sortFrozenGraph(&frozen.Graph)
	locks, err := sortedCapabilityLocks(frozen.Graph.WorkNodes, capabilities)
	if err != nil {
		return Revision{}, err
	}
	result := Revision{Schema: schema, Definition: frozen, AuthorDefinition: author, Capabilities: locks}
	raw, err := json.Marshal(result)
	if err != nil {
		return Revision{}, err
	}
	digest := sha256.Sum256(raw)
	result.Digest = hex.EncodeToString(digest[:])
	return result, nil
}

func validateFrozenDefinition(def Definition) error {
	if err := validateDefinitionHeader(def); err != nil {
		return err
	}
	if _, err := ValidateGraph(def.Graph); err != nil {
		return err
	}
	for _, node := range def.Graph.WorkNodes {
		if _, err := ExecutionNode(def, node); err != nil {
			return err
		}
	}
	return ValidateStateBinding(def)
}

func cloneFrozenDefinition(def Definition) (Definition, error) {
	raw, err := json.Marshal(def)
	if err != nil {
		return Definition{}, err
	}
	var frozen Definition
	err = json.Unmarshal(raw, &frozen)
	return frozen, err
}

func sortFrozenGraph(graph *Graph) {
	sort.Slice(graph.WorkNodes, func(i, j int) bool { return graph.WorkNodes[i].ID < graph.WorkNodes[j].ID })
	for i := range graph.WorkNodes {
		graph.WorkNodes[i].MCPAllowedTools = normalizeNodeMCPAllowedTools(graph.WorkNodes[i].MCPAllowedTools)
	}
	sort.Slice(graph.Edges, func(i, j int) bool {
		a, b := graph.Edges[i], graph.Edges[j]
		if a.Source == b.Source {
			return a.Target < b.Target
		}
		return a.Source < b.Source
	})
}

func sortedCapabilityLocks(nodes []Node, capabilities []Capability) ([]Capability, error) {
	locks := append([]Capability{}, capabilities...)
	sort.Slice(locks, func(i, j int) bool {
		if locks[i].Kind == locks[j].Kind {
			return locks[i].Ref < locks[j].Ref
		}
		return locks[i].Kind < locks[j].Kind
	})
	seen := map[string]bool{}
	for _, lock := range locks {
		digest, err := hex.DecodeString(lock.SHA256)
		key := lock.Kind + ":" + lock.Ref
		if err != nil || len(digest) != 32 || seen[key] || !lockKind(lock.Kind) {
			return nil, fmt.Errorf("invalid capability lock")
		}
		seen[key] = true
	}
	for _, node := range nodes {
		if err := validateNodeCapabilityLocks(node, seen); err != nil {
			return nil, err
		}
	}
	return locks, nil
}

func validateNodeCapabilityLocks(node Node, locks map[string]bool) error {
	for _, raw := range node.Capabilities {
		ref, _ := ParseCapabilityRef(raw)
		if !locks[ref.Kind+":"+raw] {
			return fmt.Errorf("unresolved %s release %q", ref.Kind, raw)
		}
	}
	return nil
}

// validateNodeCapabilities 检查节点的 Skill、MCP 和能力引用：格式正确，没有重复，且 MCP 工具白名单合法。
func validateNodeCapabilities(node Node) error {
	if err := validateCapabilityRefs(node.Capabilities); err != nil {
		return fmt.Errorf("WorkNode %q: %w", node.ID, err)
	}
	if err := validateNodeMCPAllowedTools(node.Capabilities, node.MCPAllowedTools); err != nil {
		return fmt.Errorf("WorkNode %q: %w", node.ID, err)
	}
	hasFrozenAgent := node.AgentRef != nil || (node.ManagedAgentRef != nil && node.ManagedAgentRef.Valid() && validManagedDigest(node.ExecutionDigest))
	if len(node.MCPToolPolicies) > 0 && !hasFrozenAgent {
		return fmt.Errorf("WorkNode %q: MCP tool policies require a frozen Agent reference", node.ID)
	}
	selected := collectSelectedMCPRefs(node.Capabilities)
	for raw, policies := range node.MCPToolPolicies {
		if _, ok := selected[raw]; !ok || policies == nil || len(policies) > maxNodeMCPAllowedTools {
			return fmt.Errorf("WorkNode %q: invalid MCP tool policies for %q", node.ID, raw)
		}
		for tool, policy := range policies {
			if !mcpToolNamePattern.MatchString(tool) || (policy != "allow" && policy != "ask" && policy != "deny") {
				return fmt.Errorf("WorkNode %q: invalid MCP tool policy for %q", node.ID, tool)
			}
		}
	}

	return nil
}

const maxNodeMCPAllowedTools = 1000

var mcpToolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func validateNodeMCPAllowedTools(capabilities []string, allowed map[string][]string) error {
	if len(allowed) == 0 {
		return nil
	}
	selectedMCP := collectSelectedMCPRefs(capabilities)
	for raw, tools := range allowed {
		if err := validateSingleMCPAllowedTools(raw, tools, selectedMCP); err != nil {
			return err
		}
	}
	return nil
}

func collectSelectedMCPRefs(capabilities []string) map[string]struct{} {
	selectedMCP := make(map[string]struct{}, len(capabilities))
	for _, raw := range capabilities {
		if ref, err := ParseCapabilityRef(raw); err == nil && ref.Kind == CapabilityMCP {
			selectedMCP[raw] = struct{}{}
		}
	}
	return selectedMCP
}

func validateSingleMCPAllowedTools(raw string, tools []string, selectedMCP map[string]struct{}) error {
	ref, err := ParseCapabilityRef(raw)
	if err != nil || ref.Kind != CapabilityMCP {
		return fmt.Errorf("mcpAllowedTools key %q 必须是有效的 mcp 能力引用", raw)
	}
	if _, ok := selectedMCP[raw]; !ok {
		return fmt.Errorf("mcpAllowedTools key %q 未在节点 capabilities 中引用", raw)
	}
	if tools == nil {
		return fmt.Errorf("mcpAllowedTools[%q] 不能为 null（省略该键表示不限制，[] 表示禁用全部工具）", raw)
	}
	if len(tools) > maxNodeMCPAllowedTools {
		return fmt.Errorf("mcpAllowedTools[%q] 工具数量超过上限 %d", raw, maxNodeMCPAllowedTools)
	}
	seen := make(map[string]struct{}, len(tools))
	for _, tool := range tools {
		if !mcpToolNamePattern.MatchString(tool) {
			return fmt.Errorf("mcpAllowedTools[%q] 包含非法工具名 %q", raw, tool)
		}
		if _, dup := seen[tool]; dup {
			return fmt.Errorf("mcpAllowedTools[%q] 包含重复工具名 %q", raw, tool)
		}
		seen[tool] = struct{}{}
	}
	return nil
}

func normalizeNodeMCPAllowedTools(allowed map[string][]string) map[string][]string {
	if len(allowed) == 0 {
		return nil
	}
	out := make(map[string][]string, len(allowed))
	for k, v := range allowed {
		if v == nil {
			continue
		}
		cloned := append([]string{}, v...)
		sort.Strings(cloned)
		out[k] = cloned
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// lockKind 报告 Revision 能否锁定这种能力。
func lockKind(kind string) bool {
	return kind == CapabilitySkill || kind == CapabilityMCP || kind == CapabilityCLI
}

func Verify(revision Revision) error {
	var frozen Revision
	var err error
	switch revision.Schema {
	case Version:
		if revision.AuthorDefinition != nil {
			return fmt.Errorf("legacy revision contains managed agent authoring data")
		}
		frozen, err = Freeze(revision.Definition, revision.Capabilities)
	case ManagedAgentVersion:
		if revision.AuthorDefinition == nil {
			return fmt.Errorf("managed agent revision has no author definition")
		}
		frozen, err = FreezeManaged(revision.Definition, *revision.AuthorDefinition, revision.Capabilities)
	default:
		return fmt.Errorf("unsupported automation revision schema")
	}
	if err != nil {
		return err
	}
	if frozen.Digest != revision.Digest {
		return fmt.Errorf("automation revision digest mismatch")
	}
	return nil
}
