package workspaceagent

import (
	"encoding/json"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func sandboxDiagnosticDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolQuery, Name: "sandbox_diagnostic_delegate", Version: "v1",
		Description:  "Delegate read-only evidence collection to the authorized project/Thread, Task WorkNode/Attempt, or Automation Run Node/Attempt Sandbox over A2A. Use kind project for a project ID, development for a conversation ID, task for a Task ID, automation for a Run ID. Historical or unavailable Sandboxes return saved evidence and explicit limitations without starting or retrying business work. For follow-up, pass delegationId from the prior receipt and omit target.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["question"],"properties":{"question":{"type":"string","minLength":1,"maxLength":8000},"delegationId":{"type":"string","minLength":1,"maxLength":200},"target":{"type":"object","required":["kind","id"],"properties":{"kind":{"enum":["project","development","task","automation"]},"id":{"type":"string","minLength":1,"maxLength":256},"generation":{"type":"integer","minimum":1},"executionGeneration":{"type":"integer","minimum":1},"workNodeId":{"type":"string","maxLength":256},"attempt":{"type":"integer","minimum":1},"nodeId":{"type":"string","maxLength":256},"attemptId":{"type":"string","maxLength":256}},"additionalProperties":false}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: 100 * time.Second, MaxOutputBytes: 128 << 10,
	}
}
