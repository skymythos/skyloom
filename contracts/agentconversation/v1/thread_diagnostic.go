package agentconversationv1

import "time"

// ThreadDiagnosticOperation 读取同一快照中的 Thread 执行与交付事实，不修改业务状态。
const ThreadDiagnosticOperation = "project.thread.diagnose"

// ThreadDiagnostic 不含正文、原始错误、仓库地址或本机路径；状态以 Runner 的当前投影为准。
// FailedTurns 仅含本代失败，RecentTurns 用于辨认后续成功；限量不改变总数。
type ThreadDiagnostic struct {
	ID                   string                       `json:"id"`
	ProjectID            string                       `json:"projectId"`
	Title                string                       `json:"title"`
	State                ThreadState                  `json:"state"`
	ExecutionState       string                       `json:"executionState"`
	ReviewState          string                       `json:"reviewState"`
	BoardColumn          string                       `json:"boardColumn"`
	BlockerCode          string                       `json:"blockerCode"`
	BlockerOwner         string                       `json:"blockerOwner"`
	ExecutionGeneration  uint64                       `json:"executionGeneration"`
	RequirementsRevision uint64                       `json:"requirementsRevision"`
	OperationRevision    uint64                       `json:"operationRevision"`
	ActiveTurnCount      int                          `json:"activeTurnCount"`
	LastTurnStatus       string                       `json:"lastTurnStatus"`
	CurrentTurnCount     int                          `json:"currentTurnCount"`
	FailedTurnCount      int                          `json:"failedTurnCount"`
	FailedTurns          []ThreadTurnDiagnostic       `json:"failedTurns"`
	RecentTurns          []ThreadTurnDiagnostic       `json:"recentTurns"`
	Truncated            bool                         `json:"truncated"`
	Delivery             *ThreadDeliveryDiagnostic    `json:"delivery,omitempty"`
	Repositories         []ThreadRepositoryDiagnostic `json:"repositories"`
	PublicationReceipts  int                          `json:"publicationReceipts"`
	Limitations          []string                     `json:"limitations"`
}

// ThreadTurnDiagnostic 的 FailureCode 仅允许固定平台错误码；未知码统一为 unclassified。
type ThreadTurnDiagnostic struct {
	ID                  string     `json:"id"`
	Status              string     `json:"status"`
	ExecutionGeneration uint64     `json:"executionGeneration"`
	FailureCode         string     `json:"failureCode,omitempty"`
	CompletedAt         *time.Time `json:"completedAt,omitempty"`
}

// ThreadDeliveryDiagnostic 只提供当前代次的证据缺口与验证状态，不提供最终正文或文件内容。
type ThreadDeliveryDiagnostic struct {
	ID              string   `json:"id"`
	TurnID          string   `json:"turnId"`
	ExecutionStatus string   `json:"executionStatus"`
	MissingEvidence []string `json:"missingEvidence"`
	TestsStatus     string   `json:"testsStatus"`
}

// ThreadRepositoryDiagnostic 表达登记完整性；RegisteredHead 不是实时 Git 工作区快照。
type ThreadRepositoryDiagnostic struct {
	Index              int      `json:"index"`
	RegisteredHead     string   `json:"registeredHead,omitempty"`
	RegistrationIssues []string `json:"registrationIssues"`
}
