package runnerv1

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	runnerpb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/protobuf/proto"
)

// DigestFrozenExecutionSpec returns the canonical identity of a frozen start
// request. The identity field itself is excluded from the digest.
func DigestFrozenExecutionSpec(spec *runnerpb.FrozenExecutionSpec) (string, error) {
	if spec == nil {
		return "", errors.New("frozen execution spec is required")
	}
	cloned := proto.Clone(spec).(*runnerpb.FrozenExecutionSpec)
	cloned.SpecDigest = ""
	return digestProto(cloned, "frozen execution spec")
}

func digestProto(value proto.Message, label string) (string, error) {
	encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode %s: %w", label, err)
	}
	digest := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}
