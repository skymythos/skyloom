package managedrole

import (
	"encoding/json"

	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

// MarshalJSON 区分未提供正文与显式清空，保证受管执行回执可以往返。
func (e Execution) MarshalJSON() ([]byte, error) {
	type executionJSON Execution
	var content *[]contentv1.Part
	if e.Content != nil {
		content = &e.Content
	}
	return json.Marshal(struct {
		Content *[]contentv1.Part `json:"content,omitempty"`
		*executionJSON
	}{Content: content, executionJSON: (*executionJSON)(&e)})
}
