package workspaceagent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPrepareEmployeeCreateSchemaAndCapabilityRefConstraints(t *testing.T) {
	def := employeeProposalRuntimeToolDefinition()
	tools, err := ResolveTurnRuntimeTools(TurnRuntimeTools{ProposalTool: &AuthorizedProposalTool{workspaceID: "ws-1"}})
	if err != nil {
		t.Fatalf("ResolveTurnRuntimeTools: %v", err)
	}
	var found bool
	longInstructions := strings.Repeat("中", 10000) // 30000 bytes > 16384, < 65536
	longName := "s" + strings.Repeat("a", 80)      // 81 chars > 63, <= 128
	registryAssetID := "workspace_private:team-alpha:skill:" + longName
	for _, tool := range tools {
		if tool.Definition().ProviderName() != def.ProviderName() {
			continue
		}
		found = true
		payload, err := json.Marshal(struct {
			Summary        string                  `json:"summary"`
			Name           string                  `json:"name"`
			Instructions   string                  `json:"instructions"`
			CapabilityRefs []EmployeeCapabilityRef `json:"capabilityRefs"`
		}{
			Summary:      "create employee",
			Name:         "helper",
			Instructions: longInstructions,
			CapabilityRefs: []EmployeeCapabilityRef{{
				Kind:    "skill",
				Name:    longName,
				Version: "1.0.0",
				Digest:  "sha256:" + strings.Repeat("a", 64),
				AssetID: registryAssetID,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := tool.BindArguments("ws-1", payload); err != nil {
			t.Fatalf("BindArguments rejected valid employee proposal: %v", err)
		}
	}
	if !found {
		t.Fatal("prepare_employee_create tool not found")
	}
	if !validEmployeeCapabilityRef(EmployeeCapabilityRef{
		Kind:    "skill",
		Name:    longName,
		Version: "1.0.0",
		Digest:  "sha256:" + strings.Repeat("a", 64),
		AssetID: registryAssetID,
	}) {
		t.Fatal("validEmployeeCapabilityRef rejected long name and registry capability id")
	}
}
