package groupchat

import (
	"encoding/hex"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"strings"
)

func validCollectionAttachments(r CollectRequest) bool {
	if len(r.Attachments) > 20 {
		return false
	}
	seen := map[string]bool{}
	for _, a := range r.Attachments {
		if _, err := hex.DecodeString(a.ID); err != nil {
			return false
		}
		if seen[a.ID] || !validAttachment(a, r.ExternalMessageID) {
			return false
		}
		seen[a.ID] = true
	}
	return true
}

func validAttachment(a gc.Attachment, message string) bool {
	return len(a.ID) == 64 && a.MessageID == message && a.ResourceKey != "" && len(a.ResourceKey) <= 500 && !strings.ContainsAny(a.ResourceKey, "/\\\x00\r\n") && len(a.Name) <= 1000 && (a.Kind == "file" || a.Kind == "image")
}
