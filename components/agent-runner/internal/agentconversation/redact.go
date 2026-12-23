package agentconversation

import "bytes"

func redact(data []byte, secret string) []byte {
	encoded := encode(secret)
	return bytes.ReplaceAll(data, encoded[1:len(encoded)-1], []byte("[REDACTED]"))
}
