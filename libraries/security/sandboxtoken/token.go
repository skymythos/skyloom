package sandboxtoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"strings"
)

const DaemonTokenEnv = "FUSION_SANDBOX_DAEMON_TOKEN"

func DeriveDaemonToken(key []byte, kind, sandboxID string, generation uint64) string {
	k := strings.TrimSpace(kind)
	sb := strings.TrimSpace(sandboxID)
	if len(key) < 32 || k == "" || sb == "" {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	writeField := func(s string) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(min(len(s), math.MaxUint32))) // #nosec G115 -- clamped to uint32 max.
		_, _ = mac.Write(lenBuf[:])
		_, _ = mac.Write([]byte(s))
	}
	writeField("fusion-sandbox-daemon-v1")
	writeField(k)
	writeField(sb)
	var genBuf [8]byte
	binary.BigEndian.PutUint64(genBuf[:], generation)
	_, _ = mac.Write(genBuf[:])
	return hex.EncodeToString(mac.Sum(nil))
}
