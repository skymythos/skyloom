package workspaceagent

import (
	"context"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (a *Application) runtimeUsageSkillSources(ctx context.Context, principal identity.Principal, detail ConversationDetail) (map[string]InstructionSource, error) {
	allowed := map[string]InstructionSource{}
	if a.instructions == nil {
		return allowed, nil
	}
	sources, err := a.instructions.ResolveInstructions(ctx, principal, detail.Conversation.WorkspaceID, detail.Conversation.Type)
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		if isFrozenSkillSource(source) && source.Enabled {
			allowed[source.ID] = source
		}
	}
	return allowed, nil
}

func (a *Application) projectRuntimeSkill(ctx context.Context, principal identity.Principal, detail ConversationDetail, event Event, record native.RuntimeUsageEvent, allowed map[string]InstructionSource, access map[string]bool, skills map[string]native.RuntimeSkillUsage) {
	userSkill := false
	current, ok := observedRuntimeSkillSource(detail.Turns, event.TurnID, record, allowed)
	if ok {
		userSkill = current.Kind == "selected_skill" || current.Kind == "installed_skill"
	}
	if !ok || userSkill && a.skills == nil {
		return
	}
	key := record.ID + "\x00" + record.Version
	if a.skills != nil {
		permitted, checked := access[key]
		if !checked {
			_, err := a.skills.ResolveChatSkills(ctx, principal, detail.Conversation.WorkspaceID, []SkillReference{{CapabilityID: record.ID, ReleaseVersion: record.Version}})
			permitted = err == nil
			access[key] = permitted
		}
		if !permitted {
			return
		}
	}
	name := record.Name
	if name == "" {
		name = current.Name
	}
	skills[key] = native.RuntimeSkillUsage{ID: record.ID, Name: name, ReleaseVersion: record.Version, LastUsedTurnID: event.TurnID}
}

func observedRuntimeSkillSource(turns []Turn, turnID string, record native.RuntimeUsageEvent, allowed map[string]InstructionSource) (InstructionSource, bool) {
	for _, turn := range turns {
		if turn.ID != turnID || turn.Instructions == nil {
			continue
		}
		for _, source := range turn.Instructions.Sources {
			if (source.Kind == "selected_skill" || source.Kind == "installed_skill") && source.Enabled && source.ID == record.ID && source.Version == record.Version {
				return source, true
			}
		}
	}
	source, ok := allowed[record.ID]
	return source, ok && source.Kind == "system_skill"
}
