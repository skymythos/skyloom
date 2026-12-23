package collaboration

import (
	"encoding/json"

	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

// MarshalJSON 区分成员尚无正文和显式清空的正文。
func (s Session) MarshalJSON() ([]byte, error) {
	type sessionJSON Session
	var content *[]contentv1.Part
	if s.LastContent != nil {
		content = &s.LastContent
	}
	return json.Marshal(struct {
		LastContent *[]contentv1.Part `json:"lastContent,omitempty"`
		*sessionJSON
	}{LastContent: content, sessionJSON: (*sessionJSON)(&s)})
}

// MarshalJSON 保留完成回执中的显式空正文。
func (r InvocationResult) MarshalJSON() ([]byte, error) {
	type resultJSON InvocationResult
	var content *[]contentv1.Part
	if r.Content != nil {
		content = &r.Content
	}
	return json.Marshal(struct {
		Content *[]contentv1.Part `json:"content,omitempty"`
		*resultJSON
	}{Content: content, resultJSON: (*resultJSON)(&r)})
}
