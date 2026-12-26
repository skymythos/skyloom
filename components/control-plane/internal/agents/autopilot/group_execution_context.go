package autopilot

import (
	"context"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// GroupCredentialAttribution 回传某次群聊托管会话实际命中的凭据来源与冻结单价。
type GroupCredentialAttribution struct {
	Source  string // "member" | "bot"
	Pricing llmcost.Snapshot
}

type GroupExecutionOptions struct {
	TriggerMode         string
	GroupID             string
	ScheduleID          string
	ScheduleRunID       string
	TraceID             string
	Depth               int
	ProposerUserID      string
	AllowDelegationOut  bool
	AllowMemoryWrite    bool
	CostAttribution     string
	OpenExternalCaller  bool
	OpenWorkspaceGuest  bool
	ExternalChatID      string
	ExternalProvider    string
	ExternalTenantKey   string
	ExternalUnionID     string
	ExternalOpenID      string
	ResolvedAttribution *GroupCredentialAttribution
}

type groupExecutionOptionsKey struct{}

func WithGroupExecutionOptions(ctx context.Context, opt GroupExecutionOptions) context.Context {
	return context.WithValue(ctx, groupExecutionOptionsKey{}, opt)
}

func GroupExecutionOptionsFromContext(ctx context.Context) (GroupExecutionOptions, bool) {
	if ctx == nil {
		return GroupExecutionOptions{}, false
	}
	v, ok := ctx.Value(groupExecutionOptionsKey{}).(GroupExecutionOptions)
	return v, ok && (v.GroupID != "" || v.TriggerMode != "")
}

func IsUnattendedScheduledContext(ctx context.Context) bool {
	opt, ok := GroupExecutionOptionsFromContext(ctx)
	return ok && opt.TriggerMode == "scheduled"
}

func IsUnattendedGroupExecutionContext(ctx context.Context) bool {
	opt, ok := GroupExecutionOptionsFromContext(ctx)
	return ok && (opt.TriggerMode == "scheduled" || opt.TriggerMode == "delegation")
}

// IsOpenGroupCallerContext 报告当前群聊调用是否来自开放模式下的免绑号成员或跨工作区访客。
func IsOpenGroupCallerContext(ctx context.Context) bool {
	opt, ok := GroupExecutionOptionsFromContext(ctx)
	return ok && (opt.OpenExternalCaller || opt.OpenWorkspaceGuest)
}

func isOpenExternalGroupContext(ctx context.Context) bool {
	opt, ok := GroupExecutionOptionsFromContext(ctx)
	return ok && opt.OpenExternalCaller
}

func isOpenOrUnattendedGroupContext(ctx context.Context) bool {
	return IsUnattendedGroupExecutionContext(ctx) || IsOpenGroupCallerContext(ctx)
}

func resolveGroupSessionReleasePrincipal(ctx context.Context, workspaceID, actorID string, p iam.Principal, hasPrincipal bool) (iam.Principal, error) {
	if !hasPrincipal {
		return buildSyntheticGroupPrincipal(ctx, workspaceID, actorID)
	}
	return validateAndScopeGroupCaller(ctx, workspaceID, actorID, p)
}

func buildSyntheticGroupPrincipal(ctx context.Context, workspaceID, actorID string) (iam.Principal, error) {
	trimmed := strings.TrimSpace(actorID)
	if !isOpenOrUnattendedGroupContext(ctx) || trimmed == "" {
		return iam.Principal{}, ErrForbidden
	}
	return iam.Principal{
		SubjectID:    trimmed,
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{workspaceID},
		Memberships:  []iam.Membership{{WorkspaceID: workspaceID, Role: iam.WorkspaceMember}},
	}, nil
}

func validateAndScopeGroupCaller(ctx context.Context, workspaceID, actorID string, p iam.Principal) (iam.Principal, error) {
	if p.SubjectID == "" || p.SubjectID != actorID || p.IsService() || (p.Status != "" && p.Status != iam.UserActive) {
		return iam.Principal{}, ErrForbidden
	}
	if !p.CanAccessWorkspace(workspaceID) {
		if !IsOpenGroupCallerContext(ctx) {
			return iam.Principal{}, ErrForbidden
		}
		p.WorkspaceIDs = append(append([]string(nil), p.WorkspaceIDs...), workspaceID)
		p.Memberships = append(append([]iam.Membership(nil), p.Memberships...), iam.Membership{WorkspaceID: workspaceID, Role: iam.WorkspaceMember})
	}
	return p, nil
}

// RecordResolvedGroupAttribution 记录本次群托管会话实际解析命中的凭据来源与单价。
func RecordResolvedGroupAttribution(ctx context.Context, source string, pricing llmcost.Snapshot) {
	opt, ok := GroupExecutionOptionsFromContext(ctx)
	if !ok || opt.ResolvedAttribution == nil {
		return
	}
	opt.ResolvedAttribution.Source = source
	opt.ResolvedAttribution.Pricing = pricing
}

func DowngradeAskPoliciesToDeny(in *managed.ToolPolicySet) *managed.ToolPolicySet {
	if in == nil {
		return nil
	}
	out := &managed.ToolPolicySet{
		Default: downgradePolicyRule(in.Default),
	}
	if len(in.Tools) > 0 {
		out.Tools = make(map[string]managed.ToolPolicy, len(in.Tools))
		for k, v := range in.Tools {
			out.Tools[k] = downgradePolicyRule(v)
		}
	}
	if len(in.Servers) > 0 {
		out.Servers = make(map[string]*managed.ToolPolicySet, len(in.Servers))
		for srv, rules := range in.Servers {
			out.Servers[srv] = DowngradeAskPoliciesToDeny(rules)
		}
	}
	return out
}

func downgradePolicyRule(p managed.ToolPolicy) managed.ToolPolicy {
	if p == managed.ToolPolicyAsk {
		return managed.ToolPolicyDeny
	}
	return p
}

func AllowedGroupCollabTools(opt GroupExecutionOptions) []string {
	tools := []string{
		api.ToolGroupRosterList,
		api.ToolGroupDelegationStatus,
	}
	if opt.AllowDelegationOut && opt.Depth < 2 {
		tools = append(tools, api.ToolGroupDelegateTask)
	}
	if opt.TriggerMode != "scheduled" && opt.TriggerMode != "delegation" {
		tools = append(tools, api.ToolGroupSchedulePropose)
	}
	if opt.TriggerMode == "scheduled" && opt.AllowMemoryWrite {
		tools = append(tools, api.ToolGroupScheduleStageMemory)
	}
	return tools
}
