package agentconversationv1

const (
	OperationPersonalChatAccept   = "personal-chat.accept"
	OperationPersonalChatComplete = "personal-chat.complete"
	PersonalChatSource            = "subscription"
)

// PersonalChatCompletion contains only the printable terminal result of the
// approved personal Runner job. It never carries provider credentials.
type PersonalChatCompletion struct {
	Reply  string `json:"reply,omitempty"`
	Failed bool   `json:"failed,omitempty"`
}
