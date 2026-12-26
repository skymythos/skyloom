package internalgateway

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

func LoadPlatformKeyringFile(path string) (string, map[string][]byte, error) {
	// #nosec G304,G703 -- path originates from platform env FUSION_ENCRYPTION_KEYRING_FILE.
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	var doc struct {
		ActiveVersion string            `json:"active_version"`
		Keys          map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", nil, fmt.Errorf("decode keyring json: %w", err)
	}
	active := strings.TrimSpace(doc.ActiveVersion)
	if active == "" || len(doc.Keys) == 0 {
		return "", nil, errors.New("keyring requires active_version and keys")
	}
	out := make(map[string][]byte, len(doc.Keys))
	for ver, encoded := range doc.Keys {
		decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if decErr != nil {
			return "", nil, fmt.Errorf("decode keyring version %q: %w", ver, decErr)
		}
		out[strings.TrimSpace(ver)] = decoded
	}
	return active, out, nil
}
