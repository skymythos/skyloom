package agentruntime

import "strings"

// RuntimePresentation contains provider-returned display data, never model history.
// Signatures and encrypted reasoning are deliberately absent from this contract.
type RuntimePresentation struct {
	Reasoning          string   `json:"reasoning,omitempty"`
	TraceIDs           []string `json:"traceIds,omitempty"`
	ReasoningTruncated bool     `json:"reasoningTruncated,omitempty"`
	// FailureReason is a stable, provider-body-free category for a failed runtime call.
	FailureReason        string               `json:"failureReason,omitempty"`
	FailureStage         string               `json:"failureStage,omitempty"`
	FailureStatusCode    int                  `json:"failureStatusCode,omitempty"`
	FailureTransportCode string               `json:"failureTransportCode,omitempty"`
	FailureMessage       string               `json:"failureMessage,omitempty"`
	ToolArgumentFailure  *ToolArgumentFailure `json:"toolArgumentFailure,omitempty"`
}

// ToolArgumentFailure contains only structural metadata, never argument content.
type ToolArgumentFailure struct {
	ToolName      string `json:"toolName"`
	Issue         string `json:"issue"`
	ArgumentBytes int    `json:"argumentBytes"`
	JSONOffset    int64  `json:"jsonOffset,omitempty"`
}

func (p *RuntimePresentation) Append(reasoning, traceID string) {
	const limit = 32 << 10
	if reasoning != "" {
		if p.Reasoning != "" {
			p.Reasoning += "\n\n"
		}
		p.Reasoning += reasoning
		if len(p.Reasoning) > limit {
			p.Reasoning = strings.ToValidUTF8(p.Reasoning[:limit], "")
			p.ReasoningTruncated = true
		}
	}
	traceID = strings.TrimSpace(traceID)
	if len(traceID) == 0 || len(traceID) > 256 || len(p.TraceIDs) >= 12 {
		return
	}
	for _, c := range traceID {
		if c < 33 || c > 126 {
			return
		}
	}
	for _, id := range p.TraceIDs {
		if id == traceID {
			return
		}
	}
	p.TraceIDs = append(p.TraceIDs, traceID)
}
