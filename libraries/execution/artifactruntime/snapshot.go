package artifactruntime

import "maps"

// Snapshot is the value-free evidence persisted with an execution. Content is
// deliberately excluded because it may contain resolved credentials.
type Snapshot struct {
	Binding    Binding `json:"binding"`
	SnapshotID string  `json:"snapshotId"`
	Digest     string  `json:"digest"`
}

func CloneBinding(binding Binding) Binding {
	cloned := binding
	cloned.MCPToolPolicies = maps.Clone(binding.MCPToolPolicies)
	if binding.AllowedTools != nil {
		cloned.AllowedTools = make([]string, len(binding.AllowedTools))
		copy(cloned.AllowedTools, binding.AllowedTools)
	}
	return cloned
}

func CloneSelection(selection *Selection) *Selection {
	if selection == nil {
		return nil
	}
	cloned := *selection
	if selection.Artifacts != nil {
		cloned.Artifacts = make([]Binding, len(selection.Artifacts))
		for index, item := range selection.Artifacts {
			cloned.Artifacts[index] = CloneBinding(item)
		}
	}
	return &cloned
}

func (p Payload) Snapshots() []Snapshot {
	result := make([]Snapshot, len(p.Configurations))
	for index, configuration := range p.Configurations {
		result[index] = Snapshot{Binding: CloneBinding(configuration.Binding), SnapshotID: configuration.SnapshotID, Digest: configuration.Digest}
	}
	return result
}
