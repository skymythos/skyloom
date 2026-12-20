package response

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
)

func InboxDigest(fields ...any) string {
	data, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func InboxNotModified(w http.ResponseWriter, r *http.Request, digest string) bool {
	if digest == "" || w.Header().Get("X-Fusion-Inbox-Revision") == "" {
		return false
	}
	tag := `W/"inbox-v1-` + digest + `"`
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") != tag {
		return false
	}
	w.WriteHeader(http.StatusNotModified)
	return true
}
