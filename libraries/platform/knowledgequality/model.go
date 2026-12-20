// Package knowledgequality defines versioned knowledge participation evidence.
package knowledgequality

import "time"

type Hit struct {
	KnowledgeBaseID string  `json:"knowledgeBaseId"`
	DocumentID      string  `json:"documentId"`
	RevisionID      string  `json:"revisionId"`
	ChunkID         string  `json:"chunkId,omitempty"`
	Rank            int     `json:"rank"`
	Score           float64 `json:"score"`
	Usage           string  `json:"usage,omitempty"`
}

type Event struct {
	Phase            string      `json:"phase,omitempty"`
	PolicyRevision   uint64      `json:"policyRevision"`
	ContextSource    string      `json:"contextSource,omitempty"`
	ID               string      `json:"id"`
	Version          int         `json:"version"`
	Name             string      `json:"name"`
	At               time.Time   `json:"at"`
	OrganizationID   string      `json:"organizationId"`
	WorkspaceID      string      `json:"workspaceId"`
	ConversationID   string      `json:"conversationId,omitempty"`
	TurnID           string      `json:"turnId,omitempty"`
	ExecutionKind    string      `json:"executionKind,omitempty"`
	TaskID           string      `json:"taskId"`
	RunID            string      `json:"runId"`
	FlowID           string      `json:"flowId,omitempty"`
	FlowVersion      string      `json:"flowVersion,omitempty"`
	WorkNodeID       string      `json:"workNodeId,omitempty"`
	Attempt          int         `json:"attempt,omitempty"`
	SubjectID        string      `json:"-"`
	EvidenceID       string      `json:"evidenceId,omitempty"`
	ReportID         string      `json:"reportId,omitempty"`
	Skill            string      `json:"skill,omitempty"`
	Source           string      `json:"source"`
	Outcome          string      `json:"outcome"`
	ErrorCode        string      `json:"errorCode,omitempty"`
	DurationMS       int64       `json:"durationMs"`
	KnowledgeBaseIDs []string    `json:"knowledgeBaseIds"`
	Hits             []Hit       `json:"hits"`
	Helpfulness      string      `json:"helpfulness,omitempty"`
	IssueCodes       []string    `json:"issueCodes,omitempty"`
	Evaluation       *Evaluation `json:"evaluation,omitempty"`
	TraceID          string      `json:"traceId,omitempty"`
	SpanID           string      `json:"spanId,omitempty"`
}

type Evaluation struct {
	Source            string `json:"source"`
	Version           string `json:"version"`
	DatasetVersion    string `json:"datasetVersion,omitempty"`
	K                 int    `json:"k"`
	RelevantRetrieved int    `json:"relevantRetrieved"`
	RelevantTotal     *int   `json:"relevantTotal,omitempty"`
	RetrievedJudged   int    `json:"retrievedJudged"`
	AnswerCorrect     *bool  `json:"answerCorrect,omitempty"`
}

type Ratio struct {
	Numerator   int      `json:"numerator"`
	Denominator int      `json:"denominator"`
	Value       *float64 `json:"value"`
}

type Metrics struct {
	Queries            int   `json:"queries"`
	Failures           int   `json:"failures"`
	NoResults          Ratio `json:"noResults"`
	ReportCoverage     Ratio `json:"reportCoverage"`
	Recall             Ratio `json:"recall"`
	Precision          Ratio `json:"precision"`
	AnswerAccuracy     Ratio `json:"answerAccuracy"`
	EvaluationCoverage Ratio `json:"evaluationCoverage"`
}

type Query struct {
	WorkspaceID     string
	TaskID          string
	FlowID          string
	KnowledgeBaseID string
	From            time.Time
	To              time.Time
	Limit           int
}

type View struct {
	Availability string    `json:"availability"`
	Source       string    `json:"source"`
	UpdatedAt    time.Time `json:"updatedAt"`
	Events       []Event   `json:"events"`
	Metrics      Metrics   `json:"metrics"`
	Warnings     []string  `json:"warnings"`
	Truncated    bool      `json:"truncated"`
}
