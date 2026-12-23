package workspaceagent

const assistantThreadTurnSchema = `{"type":"object","additionalProperties":false,
"required":["id","status","executionGeneration"],"properties":{
"id":{"type":"string"},"status":{"type":"string"},"executionGeneration":{"type":"integer"},
"failureCode":{"type":"string"},"completedAt":{"type":"string"}}}`

const assistantThreadDiagnosticSchema = `{"type":"object","additionalProperties":false,
"required":["id","projectId","title","state","executionState","reviewState","boardColumn","blockerCode","blockerOwner",
"executionGeneration","requirementsRevision","operationRevision","activeTurnCount","lastTurnStatus","currentTurnCount",
"failedTurnCount","failedTurns","recentTurns","truncated","repositories","publicationReceipts","limitations"],
"properties":{
"id":{"type":"string"},"projectId":{"type":"string"},"title":{"type":"string"},"state":{"type":"string"},
"executionState":{"type":"string"},"reviewState":{"type":"string"},"boardColumn":{"type":"string"},
"blockerCode":{"type":"string"},"blockerOwner":{"type":"string"},"executionGeneration":{"type":"integer"},
"requirementsRevision":{"type":"integer"},"operationRevision":{"type":"integer"},"activeTurnCount":{"type":"integer"},
"lastTurnStatus":{"type":"string"},"currentTurnCount":{"type":"integer"},"failedTurnCount":{"type":"integer"},
"failedTurns":{"type":"array","maxItems":8,"items":` + assistantThreadTurnSchema + `},
"recentTurns":{"type":"array","maxItems":3,"items":` + assistantThreadTurnSchema + `},"truncated":{"type":"boolean"},
"publicationReceipts":{"type":"integer"},"limitations":{"type":"array","maxItems":3,"items":{"type":"string"}},
"repositories":{"type":"array","maxItems":20,"items":{"type":"object","additionalProperties":false,
"required":["index","registrationIssues"],"properties":{"index":{"type":"integer"},"registeredHead":{"type":"string"},
"registrationIssues":{"type":"array","maxItems":6,"items":{"type":"string"}}}}},
"delivery":{"type":"object","additionalProperties":false,"required":["id","turnId","executionStatus","missingEvidence","testsStatus"],
"properties":{"id":{"type":"string"},"turnId":{"type":"string"},"executionStatus":{"type":"string"},
"missingEvidence":{"type":"array","maxItems":3,"items":{"type":"string"}},"testsStatus":{"type":"string"}}}
}}`
