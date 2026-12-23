package artifactschema

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

const requirementsSchema = "contracts/artifactschema/schemas/backend-tdd/requirements-contract.schema.json"

func TestValidateRejectsIncompleteRequirementsContract(t *testing.T) {
	digest, err := Digest(requirementsSchema)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(fmt.Sprintf(`{"schemaVersion":"fusion.backend-tdd/v1","schemaDigest":%q,"taskId":"task-1","workNodeId":"requirements","attempt":1,"generatedAt":"2026-08-20T00:00:00Z","inputDigests":{},"payload":{}}`, digest))
	if err := Validate(requirementsSchema, digest, content); err == nil {
		t.Fatal("Validate() error = nil, want missing acceptanceCriteria error")
	}
}

func TestValidateAcceptsRequirementsContract(t *testing.T) {
	digest, err := Digest(requirementsSchema)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(fmt.Sprintf(`{"schemaVersion":"fusion.backend-tdd/v1","schemaDigest":%q,"taskId":"task-1","workNodeId":"requirements","attempt":1,"generatedAt":"2026-08-20T00:00:00Z","inputDigests":{},"payload":{"acceptanceCriteria":["works"]}}`, digest))
	if err := Validate(requirementsSchema, digest, content); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsInvalidGeneratedAt(t *testing.T) {
	digest, err := Digest(requirementsSchema)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(fmt.Sprintf(`{"schemaVersion":"fusion.backend-tdd/v1","schemaDigest":%q,"taskId":"task-1","workNodeId":"requirements","attempt":1,"generatedAt":"tomorrow","inputDigests":{},"payload":{"acceptanceCriteria":["works"]}}`, digest))
	if err := Validate(requirementsSchema, digest, content); err == nil {
		t.Fatal("Validate() error = nil, want invalid date-time error")
	}
}

func TestDigestMatchesSchemaBytes(t *testing.T) {
	content, err := Content(requirementsSchema)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%x", sha256.Sum256(content))
	if got, err := Digest(requirementsSchema); err != nil || got != want {
		t.Fatalf("Digest() = %q, %v; want %q, nil", got, err, want)
	}
}
