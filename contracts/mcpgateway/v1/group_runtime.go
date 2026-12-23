package mcpgateway

import (
	"encoding/base64"
	"encoding/json"
	"errors"
)

const (
	GroupRuntimeScopeHeader           = "X-Fusion-Group-Runtime-Scope"
	BuiltinGroupRosterPath            = "/internal/v1/group-runtime/roster"
	BuiltinGroupDelegationsPath       = "/internal/v1/group-runtime/delegations"
	BuiltinGroupScheduleProposalsPath = "/internal/v1/group-runtime/schedule-proposals"
	BuiltinGroupStagedMemoriesPath    = "/internal/v1/group-runtime/staged-memories"

	AuthTypeBuiltinGroupCollab = "builtin_group_collab"
	GroupCollabServerName      = "skymythos-group-collab"

	ToolGroupRosterList          = "skymythos_group_roster_list"
	ToolGroupDelegateTask        = "skymythos_group_delegate_task"
	ToolGroupDelegationStatus    = "skymythos_group_delegation_status"
	ToolGroupSchedulePropose     = "skymythos_group_schedule_propose"
	ToolGroupScheduleStageMemory = "skymythos_group_schedule_stage_memory"
)

type GroupRuntimeScope struct {
	WorkspaceID    string `json:"workspaceId"`
	GroupID        string `json:"groupId"`
	AgentKind      string `json:"agentKind"`
	AgentID        string `json:"agentId"`
	RunID          string `json:"runId,omitempty"`
	TraceID        string `json:"traceId,omitempty"`
	Depth          int    `json:"depth,omitempty"`
	TriggerMode    string `json:"triggerMode,omitempty"`
	ProposerUserID string `json:"proposerUserId,omitempty"`
}

func (g GroupRuntimeScope) Valid() bool {
	if !validScopeIdentity(g.WorkspaceID, g.GroupID, g.AgentKind, g.AgentID) {
		return false
	}
	if g.AgentKind != "managed_agent" && g.AgentKind != "platform_bot" {
		return false
	}
	if g.Depth < 0 || g.Depth > 4 {
		return false
	}
	for _, opt := range []string{g.RunID, g.TraceID, g.TriggerMode, g.ProposerUserID} {
		if opt != "" && !validScopeIdentity(opt) {
			return false
		}
	}
	return true
}

func (g GroupRuntimeScope) Equal(other GroupRuntimeScope) bool {
	return g == other
}

func EncodeGroupRuntimeScopeHeader(scope GroupRuntimeScope) (string, error) {
	if !scope.Valid() {
		return "", errors.New("invalid group runtime scope")
	}
	raw, err := json.Marshal(scope)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeGroupRuntimeScopeHeader(encoded string) (GroupRuntimeScope, error) {
	if encoded == "" || len(encoded) > 8192 {
		return GroupRuntimeScope{}, errors.New("invalid group runtime scope header")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return GroupRuntimeScope{}, err
	}
	var out GroupRuntimeScope
	if err := json.Unmarshal(raw, &out); err != nil {
		return GroupRuntimeScope{}, err
	}
	if !out.Valid() {
		return GroupRuntimeScope{}, errors.New("invalid group runtime scope payload")
	}
	return out, nil
}
