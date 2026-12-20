package automation

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// AgentReference 新编排绑定本人 Employee 的明确修订；旧 Agent Hub 发布保持只读兼容。
// 两种身份互斥，员工配置变化后需要重新选择员工，不能静默改变已发布执行定义。
type AgentReference struct {
	EmployeeID       string `json:"employeeId,omitempty"`
	EmployeeRevision uint64 `json:"employeeRevision,omitempty"`
	AssetID          string `json:"assetId,omitempty"`
	ReleaseID        string `json:"releaseId,omitempty"`
	Version          string `json:"version,omitempty"`
	Digest           string `json:"digest,omitempty"`
}

func (r ManagedAgentReference) Valid() bool {
	return r.AgentID != "" && strings.TrimSpace(r.AgentID) == r.AgentID && len(r.AgentID) <= 200 && r.Version > 0
}

func (n Node) IsManagedAuthoring() bool {
	return n.AgentRef == nil && n.Approval == nil && !n.hasInlineConfiguration() && !n.hasDerivedExecution()
}

func (n Node) hasInlineConfiguration() bool {
	return n.Model != "" || n.FallbackModel != "" || n.RuntimeOverride != "" ||
		n.Capabilities != nil || n.MCPAllowedTools != nil || n.MCPToolPolicies != nil
}

func (n Node) hasDerivedExecution() bool {
	return n.Prompt != "" || n.RolePrompt != "" || n.ModelMode != "" || n.RuntimeID != "" ||
		n.AgentCapabilities != nil || n.hasManagedExecution()
}

func (n Node) hasManagedExecution() bool {
	return n.ExecutionDigest != "" || n.ManagedImageDigest != "" || n.ManagedImageTemplateID != "" || n.ManagedProtocol != ""
}

func FreezeManaged(def, author Definition, capabilities []Capability) (Revision, error) {
	if !managedRevisionIdentityMatches(def, author) {
		return Revision{}, fmt.Errorf("invalid managed agent revision")
	}
	if err := validateManagedExecutionBindings(def.Graph.WorkNodes, author.Graph.WorkNodes); err != nil {
		return Revision{}, err
	}
	frozenAuthor, err := cloneFrozenDefinition(author)
	if err != nil {
		return Revision{}, err
	}
	return freeze(def, &frozenAuthor, capabilities, ManagedAgentVersion)
}

func managedRevisionIdentityMatches(def, author Definition) bool {
	return def.AuthoringVersion == ManagedAgentAuthoring && author.AuthoringVersion == ManagedAgentAuthoring &&
		def.WorkspaceID == author.WorkspaceID && def.ID == author.ID && def.Revision == author.Revision &&
		def.RunAs == author.RunAs && len(def.Graph.WorkNodes) == len(author.Graph.WorkNodes)
}

func validateManagedExecutionBindings(execution, authored []Node) error {
	bindings := make(map[string]Node, len(authored))
	for _, n := range authored {
		_, duplicate := bindings[n.ID]
		if !n.IsManagedAuthoring() || n.ManagedAgentRef == nil || !n.ManagedAgentRef.Valid() || duplicate {
			return fmt.Errorf("invalid managed agent author node %q", n.ID)
		}
		bindings[n.ID] = n
	}
	for _, n := range execution {
		binding, ok := bindings[n.ID]
		if !ok || !managedExecutionBindingMatches(n, binding) {
			return fmt.Errorf("invalid managed agent execution node %q", n.ID)
		}
	}
	return nil
}

func managedExecutionBindingMatches(n, author Node) bool {
	return n.ManagedAgentRef != nil && *n.ManagedAgentRef == *author.ManagedAgentRef &&
		validManagedDigest(n.ExecutionDigest) && n.AgentRef == nil && n.Model != "" && n.ModelMode == "fixed" &&
		n.RuntimeID != "" && n.Task == author.Task && n.Prompt == n.Task
}

func validManagedDigest(value string) bool {
	raw, prefixed := strings.CutPrefix(value, "sha256:")
	digest, err := hex.DecodeString(raw)
	return prefixed && err == nil && len(digest) == 32
}

func (r Revision) AuthorView() Revision {
	if r.AuthorDefinition != nil {
		r.Definition = *r.AuthorDefinition
		r.AuthorDefinition = nil
		r.Capabilities = []Capability{}
	}
	return r
}

func (d Definition) MarshalJSON() ([]byte, error) {
	type plainDefinition Definition
	if d.AuthoringVersion != ManagedAgentAuthoring {
		return json.Marshal(plainDefinition(d))
	}
	workNodes := make([]json.RawMessage, 0, len(d.Graph.WorkNodes))
	for _, node := range d.Graph.WorkNodes {
		var raw []byte
		var err error
		if node.IsManagedAuthoring() {
			raw, err = json.Marshal(managedAuthorNode{
				ID: node.ID, Name: node.Name, ManagedAgentRef: node.ManagedAgentRef, Task: node.Task,
				Inputs: node.Inputs, Outputs: node.Outputs, Timeout: node.Timeout, Retries: node.Retries,
				Environment: node.Environment, EnvironmentID: node.EnvironmentID, LarkConnectionID: node.LarkConnectionID,
			})
		} else {
			raw, err = json.Marshal(node)
		}
		if err != nil {
			return nil, err
		}
		workNodes = append(workNodes, raw)
	}
	return json.Marshal(struct {
		plainDefinition
		Graph struct {
			WorkNodes []json.RawMessage `json:"workNodes"`
			Edges     []Edge            `json:"edges"`
		} `json:"workGraph"`
	}{plainDefinition(d), struct {
		WorkNodes []json.RawMessage `json:"workNodes"`
		Edges     []Edge            `json:"edges"`
	}{workNodes, d.Graph.Edges}})
}

type managedAuthorNode struct {
	ID               string                 `json:"id"`
	Name             string                 `json:"name"`
	ManagedAgentRef  *ManagedAgentReference `json:"managedAgentRef,omitempty"`
	Task             string                 `json:"task"`
	Inputs           []Field                `json:"inputs"`
	Outputs          []Field                `json:"outputs"`
	Timeout          string                 `json:"timeout"`
	Retries          string                 `json:"retries"`
	Environment      []EnvironmentVariable  `json:"environment,omitempty"`
	EnvironmentID    string                 `json:"environmentId,omitempty"`
	LarkConnectionID string                 `json:"larkConnectionId,omitempty"`
}

func ValidateDefinitionParameters(def Definition, values map[string]any) error {
	if def.AuthoringVersion == ManagedAgentAuthoring {
		return ValidateValues(ParameterFields(def.Graph), values)
	}
	return ValidateParameters(def.Graph, values)
}
