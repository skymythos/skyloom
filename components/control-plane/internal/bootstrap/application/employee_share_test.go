package application

import (
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func TestEmployeeDefinitionAvatar(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, employeeID, templateID, preset, want string
	}{
		{"saved", "employee", "template", "diamond-blue", "diamond-blue"},
		{"legacy employee", "template", "", "", "cloud-cyan"},
		{"legacy hire", "employee", "template", "", "cloud-cyan"},
		{"invalid preset", "template", "", "invalid", "cloud-cyan"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value := employee.Instance{EmployeeID: tc.employeeID, TemplateID: tc.templateID, AvatarPreset: tc.preset, Configuration: &employee.Configuration{Instructions: "步骤"}}
			content, err := employeeDefinitionContent(value, "1.0.0")
			if err != nil {
				t.Fatal(err)
			}
			var role struct {
				AvatarPreset string `json:"avatarPreset"`
			}
			if err := json.Unmarshal(content, &role); err != nil || role.AvatarPreset != tc.want {
				t.Fatalf("avatar = %q, err=%v, want %q", role.AvatarPreset, err, tc.want)
			}
		})
	}
}

func TestSameEmployeeDefinitionIgnoresPublishVersion(t *testing.T) {
	t.Parallel()
	value := employee.Instance{EmployeeID: "emp", DisplayName: "员工", Configuration: &employee.Configuration{Responsibility: "职责", Instructions: "步骤", Capabilities: []employee.CapabilityRef{}}}
	content, err := employeeDefinitionContent(value, "9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	if !sameEmployeeDefinition(json.RawMessage(content), value) {
		t.Fatal("equivalent definition was treated as changed")
	}
	changed := value
	copyValue := *value.Configuration
	copyValue.Instructions = "changed"
	changed.Configuration = &copyValue
	if sameEmployeeDefinition(json.RawMessage(content), changed) {
		t.Fatal("changed definition was treated as unchanged")
	}
}
