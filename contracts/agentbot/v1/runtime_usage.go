package agentbotv1

// RuntimeUsage is a projection of persisted, observed execution events. An
// empty collection means that the runtime supplied no trustworthy evidence.
type RuntimeUsage struct {
	EmployeeID string                `json:"employeeId,omitempty"`
	Skills     []RuntimeSkillUsage   `json:"skills"`
	MCP        []RuntimeMCPUsage     `json:"mcp"`
	Processes  []RuntimeProcessUsage `json:"processes"`
}

type RuntimeSkillUsage struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ReleaseVersion string `json:"releaseVersion,omitempty"`
	LastUsedTurnID string `json:"lastUsedTurnId,omitempty"`
}

type RuntimeMCPUsage struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	ReleaseVersion string `json:"releaseVersion,omitempty"`
	CallCount      int    `json:"callCount"`
	ActiveCalls    int    `json:"activeCalls"`
	FailedCalls    int    `json:"failedCalls,omitempty"`
	CancelledCalls int    `json:"cancelledCalls,omitempty"`
	LastStatus     string `json:"lastStatus,omitempty"`
}

type RuntimeProcessUsage struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
}

// RuntimeUsageEvent is written only at the trusted execution boundary.
// CallID pairs an MCP invocation's start and end; EventID deduplicates replay.
type RuntimeUsageEvent struct {
	SchemaVersion int    `json:"schemaVersion"`
	EventID       string `json:"eventId"`
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Version       string `json:"version,omitempty"`
	CallID        string `json:"callId,omitempty"`
	Status        string `json:"status,omitempty"`
}

const RuntimeUsageEventType = "runtime.usage"
const RuntimeUsageSkillRead = "skill.read"
const RuntimeUsageMCPStart = "mcp.start"
const RuntimeUsageMCPEnd = "mcp.end"

// RuntimeUsageMemberMCP 仅由成员进度入口核对冻结 MCP 身份后持久化。
const RuntimeUsageMemberMCP = "member.mcp"
