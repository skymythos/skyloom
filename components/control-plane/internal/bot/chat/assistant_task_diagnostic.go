package workspaceagent

// AssistantTaskDiagnostic 提供失败节点与最近尝试的只读证据；不包含运行正文。
// Truncated 表示节点或尝试被限量，TelemetryAvailability 不等于执行结果。
type AssistantTaskDiagnostic struct {
	RuntimeAvailable      bool                    `json:"runtimeAvailable"`
	WorkNodeCount         int                     `json:"workNodeCount"`
	FailedWorkNodeCount   int                     `json:"failedWorkNodeCount"`
	TelemetryAvailability string                  `json:"telemetryAvailability"`
	Creation              *AssistantTaskCreation  `json:"creation,omitempty"`
	WorkNodes             []AssistantTaskWorkNode `json:"worknodes"`
	Truncated             bool                    `json:"truncated"`
	Limitations           []string                `json:"limitations"`
}

// AssistantTaskCreation 区分资源创建失败与 WorkNode 执行失败。
type AssistantTaskCreation struct {
	Status    string `json:"status"`
	Phase     string `json:"phase"`
	Attempt   int    `json:"attempt"`
	Retryable bool   `json:"retryable"`
}

// AssistantTaskWorkNode 保留当前状态，并独立列出历史尝试；历史失败不代表当前失败。
type AssistantTaskWorkNode struct {
	ID         string                 `json:"id"`
	Title      string                 `json:"title"`
	Status     string                 `json:"status"`
	Attempt    int                    `json:"attempt"`
	Generation int                    `json:"generation"`
	Attempts   []AssistantTaskAttempt `json:"attempts"`
}

// AssistantTaskAttempt 的 Failure 只包含从错误中提取的固定特征，不透传错误文本。
// 缺失 Telemetry 表示未取得该尝试的指标，不能解释成零调用或零耗时。
type AssistantTaskAttempt struct {
	Attempt    int                     `json:"attempt"`
	Generation int                     `json:"generation"`
	Status     string                  `json:"status"`
	Superseded bool                    `json:"superseded"`
	Failure    *AssistantTaskFailure   `json:"failure,omitempty"`
	Telemetry  *AssistantTaskTelemetry `json:"telemetry,omitempty"`
}

// AssistantTaskFailure 区分观察到的特征、诊断阶段和仍缺失的根因证据。
type AssistantTaskFailure struct {
	Category          string   `json:"category"`
	Phase             string   `json:"phase,omitempty"`
	LastRecordedPhase string   `json:"lastRecordedPhase,omitempty"`
	Signals           []string `json:"signals"`
	Limitations       []string `json:"limitations"`
	NextSteps         []string `json:"nextSteps"`
}

// AssistantTaskTelemetry 只投影已读取的尝试指标，不包含 Trace 属性或正文。
type AssistantTaskTelemetry struct {
	DurationMS int64 `json:"durationMs"`
	AgentTurns int   `json:"agentTurns"`
	LLMCalls   int   `json:"llmCalls"`
	ToolCalls  int   `json:"toolCalls"`
	ToolErrors int   `json:"toolErrors"`
}

const assistantTaskDiagnosticSchema = `{
  "type":"object","additionalProperties":false,
  "required":["runtimeAvailable","workNodeCount","failedWorkNodeCount","telemetryAvailability","worknodes","truncated","limitations"],
  "properties":{
    "runtimeAvailable":{"type":"boolean"},"workNodeCount":{"type":"integer"},"failedWorkNodeCount":{"type":"integer"},
    "telemetryAvailability":{"type":"string"},"truncated":{"type":"boolean"},
    "limitations":{"type":"array","maxItems":3,"items":{"type":"string"}},
    "creation":{"type":"object","additionalProperties":false,"required":["status","phase","attempt","retryable"],"properties":{
      "status":{"type":"string"},"phase":{"type":"string"},"attempt":{"type":"integer"},"retryable":{"type":"boolean"}}},
    "worknodes":{"type":"array","maxItems":3,"items":{"type":"object","additionalProperties":false,
      "required":["id","title","status","attempt","generation","attempts"],"properties":{
        "id":{"type":"string","maxLength":256},"title":{"type":"string","maxLength":160},"status":{"type":"string"},
        "attempt":{"type":"integer"},"generation":{"type":"integer"},
        "attempts":{"type":"array","maxItems":3,"items":{"type":"object","additionalProperties":false,
          "required":["attempt","generation","status","superseded"],"properties":{
            "attempt":{"type":"integer"},"generation":{"type":"integer"},"status":{"type":"string"},"superseded":{"type":"boolean"},
            "failure":{"type":"object","additionalProperties":false,"required":["category","signals","limitations","nextSteps"],"properties":{
              "category":{"type":"string"},"phase":{"type":"string"},"lastRecordedPhase":{"type":"string"},
              "signals":{"type":"array","maxItems":5,"items":{"type":"string"}},
              "limitations":{"type":"array","maxItems":3,"items":{"type":"string"}},
              "nextSteps":{"type":"array","maxItems":3,"items":{"type":"string"}}}},
            "telemetry":{"type":"object","additionalProperties":false,"required":["durationMs","agentTurns","llmCalls","toolCalls","toolErrors"],"properties":{
              "durationMs":{"type":"integer"},"agentTurns":{"type":"integer"},"llmCalls":{"type":"integer"},
              "toolCalls":{"type":"integer"},"toolErrors":{"type":"integer"}}}
          }}}
      }}}
  }
}`
