package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type personalInstructionsFixture struct {
	value iam.PersonalInstructions
	err   error
}

func (f personalInstructionsFixture) GetPersonalInstructions(context.Context, iam.Principal) (iam.PersonalInstructions, error) {
	return f.value, f.err
}

type systemSkillsFixture struct {
	skills []registry.ResolvedSystemSkill
	err    error
}

func (f systemSkillsFixture) ResolveSystemSkills(context.Context, iam.Principal, string) ([]registry.ResolvedSystemSkill, error) {
	return f.skills, f.err
}

// 原生 Agent Session 额外得到基础 Skill 规则；每种会话都带个人指令。
func TestChatInstructionResolverAddsNativeRulesAndPersonalInstructions(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user-a", Status: iam.UserActive, WorkspaceIDs: []string{"w"}}
	resolver := chatInstructionResolver{
		personal: personalInstructionsFixture{value: iam.PersonalInstructions{Text: "说中文", Enabled: true, Revision: 2}},
		skills:   systemSkillsFixture{skills: []registry.ResolvedSystemSkill{{CapabilityID: "skill-1", Name: "review", Version: "1.0.0"}}},
	}
	native, err := resolver.ResolveInstructions(t.Context(), principal, "w", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(native) != 3 || !strings.Contains(native[0].Content, "原生 CLI 随 Harness") || !strings.Contains(native[0].Content, "0 次工具调用") || native[1].Kind != "system_skill" || native[1].ID != "skill-1" || native[2].Kind != "personal" || !native[2].Enabled {
		t.Fatalf("native sources = %#v, %v", native, err)
	}
	chat, err := resolver.ResolveInstructions(t.Context(), principal, "w", workspaceagent.ConversationTypeAssistantChat)
	if err != nil || len(chat) != 5 || strings.Contains(chat[0].Content, "原生 CLI 随 Harness") || !strings.Contains(chat[0].Content, "0 次工具调用") || chat[1].ID != "builtin:skymythos-kg-query" || len(chat[1].Files) == 0 || chat[2].ID != "builtin:skymythos-resource-authoring" || len(chat[2].Files) == 0 || chat[2].Digest == "" || chat[3].ID != "skill-1" {
		t.Fatalf("assistant chat sources = %#v, %v", chat, err)
	}
	for _, src := range append(append([]workspaceagent.InstructionSource(nil), native...), chat...) {
		if strings.Contains(src.ID, "platform-docs") || strings.Contains(src.Name, "platform-docs") {
			t.Fatalf("unexpected platform-docs source remained: %#v", src)
		}
	}
	if _, err = resolver.ResolveInstructions(t.Context(), principal, "other", workspaceagent.ConversationTypeAssistantChat); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("a foreign Workspace was resolved: %v", err)
	}
	failing := chatInstructionResolver{personal: personalInstructionsFixture{err: errors.New("down")}, skills: systemSkillsFixture{}}
	if _, err = failing.ResolveInstructions(t.Context(), principal, "w", workspaceagent.ConversationTypeAssistantChat); err == nil {
		t.Fatal("a personal instruction outage was hidden")
	}
}
