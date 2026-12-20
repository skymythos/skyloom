package sandbox

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

var (
	digestPattern      = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	environmentPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

// ValidateCapabilityLock delegates runtime semantics to the Runner V1
// contract. Sandbox lifecycle owns only provider-neutral orchestration.
func ValidateCapabilityLock(lock CapabilityLock) error {
	return runnerv1.ValidateCapabilityLock(lock)
}

func DigestPinnedImage(image string) bool {
	return runnerv1.DigestPinnedImage(image)
}

func CapabilityLockJSON(lock CapabilityLock) (string, error) {
	if err := ValidateCapabilityLock(lock); err != nil {
		return "", err
	}
	content, err := jsonMarshalDeterministic(lock)
	if err != nil {
		return "", fmt.Errorf("encode capability lock: %w", err)
	}
	return string(content), nil
}

func safeAbsoluteHTTPPath(value string) bool {
	return strings.HasPrefix(value, "/") && path.Clean(value) == value && !strings.ContainsAny(value, "\r\n?#")
}

// jsonMarshalDeterministic exists so lock encoding has one auditable seam.
// encoding/json sorts map keys and preserves slice order.
func jsonMarshalDeterministic(value any) ([]byte, error) {
	return json.Marshal(value)
}
