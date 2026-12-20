package application

import (
	"context"
	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"slices"
	"strings"
	"unicode"
)

type automationCandidate struct {
	workspace string
	agents.FlowOverview
}

func listAutomationCandidates(ctx context.Context, runs larkAutomationRuns, p iam.Principal, current string) ([]automationCandidate, error) {
	spaces := slices.Clone(p.WorkspaceIDs)
	for _, member := range p.Memberships {
		spaces = append(spaces, member.WorkspaceID)
	}
	if p.CanAccessWorkspace(current) {
		spaces = append(spaces, current)
	}
	slices.Sort(spaces)
	var result []automationCandidate
	for _, workspace := range slices.Compact(spaces) {
		if workspace == "" {
			continue
		}
		flows, err := runs.ListFlows(ctx, p, workspace)
		if err != nil {
			return nil, err
		}
		for _, flow := range flows {
			result = append(result, automationCandidate{workspace, flow})
		}
	}
	return result, nil
}

// selectAutomationCandidate 不依赖群绑定；重名必须使用 workspace/ID 消歧。
func selectAutomationCandidate(flows []automationCandidate, raw string) (string, string, string, uint64) {
	raw = strings.TrimLeftFunc(raw, unicode.IsSpace)
	head, _ := automationArgument(raw)
	if head == "run" {
		raw = strings.TrimLeftFunc(raw[len(head):], unicode.IsSpace)
	}
	var found *automationCandidate
	matched := 0
	for i := range flows {
		f := &flows[i]
		length := f.matchLength(raw)
		if length == 0 || length < matched {
			continue
		}
		if length == matched {
			found = nil
			continue
		}
		found, matched = f, length
	}
	if found == nil {
		return "", "", "", 0
	}
	return found.workspace, found.ID, strings.TrimLeftFunc(raw[matched:], unicode.IsSpace), *found.PublishedRevision
}

func automationCandidateChoices(flows []automationCandidate) string {
	lines := []string{"使用 /automation run <流程名称> [需求]；重名时使用 WorkspaceID/流程ID。"}
	for _, flow := range flows {
		if flow.Paused || flow.PublishedRevision == nil {
			continue
		}
		lines = append(lines, flow.Name+"（"+flow.workspace+"/"+flow.ID+"）")
	}
	if len(lines) == 1 {
		return "没有可运行的已发布流程。"
	}
	return strings.Join(lines, "\n")
}

func (b *larkPlatformBackend) automationOrigin(session bot.Session, input bot.Input) *automation.MessageOrigin {
	if input.Event == nil {
		return nil
	}
	event := input.Event
	root := event.ThreadID
	if root == "" {
		root = event.MessageID
	}
	return &automation.MessageOrigin{AppID: b.External.config.AppID, Provider: event.Provider, ConnectionID: b.External.config.ConnectionID, TenantID: event.TenantID, ChatID: event.ChatID, RootMessageID: root, MessageID: event.MessageID, Group: session.Group}
}

func (f automationCandidate) matchLength(raw string) int {
	if f.Paused || f.PublishedRevision == nil {
		return 0
	}
	matched := 0
	for _, target := range []string{f.Name, f.ID, f.workspace + "/" + f.ID} {
		if target == "" || !strings.HasPrefix(raw, target) {
			continue
		}
		rest := raw[len(target):]
		if rest == "" || strings.TrimLeftFunc(rest, unicode.IsSpace) != rest {
			matched = max(matched, len(target))
		}
	}
	return matched
}
