package application

import (
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

func TestConfirmedFormationPublicationUsesPlanWithoutReplacingMethodSkill(t *testing.T) {
	t.Parallel()
	f := employeelearning.Formation{Plan: &employeelearning.FormationPlan{Name: "发布检查员", Responsibility: "核对发布结果"}, Request: employeelearning.FormRequest{RequireConfirmation: true, Name: "原始用户创建目标", Intent: "用户希望从经验创建员工"}}
	entries := []employee.Experience{{Title: "方法一", Content: "核对构建产物。"}}
	if formationDisplayName(f) != f.Plan.Name || formationResponsibility(f) != f.Plan.Responsibility || !strings.Contains(formationRoleInstructions(f, entries), "职责目标：核对发布结果") {
		t.Fatal("confirmed role name or responsibility differs from preview")
	}
	child := f
	child.Request.Name = "方法一"
	child.Request.Intent = "复用方法：方法一"
	instructions := experienceInstructions(child, entries)
	if !strings.Contains(instructions, "职责目标：复用方法：方法一") || strings.Contains(instructions, f.Plan.Responsibility) {
		t.Fatalf("parent role replaced method goal: %s", instructions)
	}
	if f.Request.Intent != "用户希望从经验创建员工" {
		t.Fatal("original user goal mutated")
	}
	f.Request.RequireConfirmation = false
	if formationDisplayName(f) != f.Request.Name || formationResponsibility(f) != f.Request.Intent || !strings.Contains(formationRoleInstructions(f, entries), f.Request.Intent) {
		t.Fatal("legacy or automatic publication changed")
	}
}
