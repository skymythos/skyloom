package conversation

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

func NewLeaseToken(id, worker string, now time.Time) string {
	return newLeaseToken(id, worker, now)
}

func newLeaseToken(id, worker string, now time.Time) string {
	digest := sha256.Sum256([]byte(id + "\x00" + worker + "\x00" + now.UTC().Format(time.RFC3339Nano)))
	return hex.EncodeToString(digest[:])
}
