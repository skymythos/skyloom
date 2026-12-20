package agentconversationv1

import (
	"reflect"
	"testing"
)

func TestPlatformAssistantAssignment(t *testing.T) {
	valid := InstructionSource{Kind: "employee_assignment", ID: PlatformAssistantEmployeeID, Name: "平台助手", Version: "1", Enabled: true}
	disabled := valid
	disabled.Enabled = false
	unknownVersion := valid
	unknownVersion.Version = "2"
	otherID := valid
	otherID.ID = "another-employee"
	tests := []struct {
		name     string
		snapshot *InstructionSnapshot
		want     bool
	}{
		{"nil", nil, false},
		{"no assignment", &InstructionSnapshot{Sources: []InstructionSource{{Kind: "personal", ID: "personal"}}}, false},
		{"valid", &InstructionSnapshot{Sources: []InstructionSource{{Kind: "personal"}, valid}}, true},
		{"disabled", &InstructionSnapshot{Sources: []InstructionSource{disabled}}, false},
		{"unknown version", &InstructionSnapshot{Sources: []InstructionSource{unknownVersion}}, false},
		{"other id", &InstructionSnapshot{Sources: []InstructionSource{otherID}}, false},
		{"duplicate", &InstructionSnapshot{Sources: []InstructionSource{valid, valid}}, false},
		{"mixed assignments", &InstructionSnapshot{Sources: []InstructionSource{valid, otherID}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, ok := PlatformAssistantAssignment(tt.snapshot)
			if ok != tt.want {
				t.Fatalf("valid=%v, want %v", ok, tt.want)
			}
			if ok && !reflect.DeepEqual(source, valid) {
				t.Fatalf("assignment=%+v, want %+v", source, valid)
			}
		})
	}
}
