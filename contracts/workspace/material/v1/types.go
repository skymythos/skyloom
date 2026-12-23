// Package workspacematerial defines internal Agent input preparation, not user file editing.
package workspacematerial

// ImportRequest only names an immutable material slot; callers cannot select an arbitrary path or action.
type ImportRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	InputID        string `json:"inputId"`
	AttachmentID   string `json:"attachmentId"`
	Extension      string `json:"extension"`
	ContentBase64  string `json:"contentBase64"`
	ContentDigest  string `json:"contentDigest"`
}

// ImportResult observes normal preparation, without claiming a grant or writer quiescence.
type ImportResult struct {
	Path          string `json:"path"`
	ContentDigest string `json:"contentDigest"`
	State         string `json:"state"`
}
