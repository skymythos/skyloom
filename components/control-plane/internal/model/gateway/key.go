package llmgateway

import (
	"fmt"
	"os"
	"path/filepath"
)

// LoadEncryptionKey reads platform-managed key material. The control plane
// never creates or persists its root encryption key; Kubernetes Secret, KMS or
// another deployment-owned secret manager must materialize it read-only.
func LoadEncryptionKey(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%w: encryption key path must be absolute", ErrInvalid)
	}
	value, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read encryption key: %w", err)
	}
	if len(value) != 32 {
		return nil, fmt.Errorf("%w: encryption key must contain exactly 32 bytes", ErrInvalid)
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%w: encryption key must be a non-writable regular file", ErrInvalid)
	}
	return value, nil
}
