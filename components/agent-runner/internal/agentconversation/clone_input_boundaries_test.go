package agentconversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectCloneRequestIDBoundaryValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, requestID string
		valid           bool
	}{
		{"128-bytes", strings.Repeat("r", 128), true},
		{"129-bytes", strings.Repeat("r", 129), false},
		{"nul", "request\x00suffix", false},
		{"cr", "request\rsuffix", false},
		{"lf", "request\nsuffix", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			p := createProjectFixture(t, s, "request-boundary")
			q := projectCloneRequest(p.ID, "request-boundary-job")
			var input cloneInput
			_ = json.Unmarshal(q.Value, &input)
			input.RequestID = tc.requestID
			q.Value = encode(input)
			value, err := s.Clone(t.Context(), q)
			if !tc.valid {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("invalid requestId admitted: %v", err)
				}
				if count := projectCloneListCount(t, s, p.ID); count != 0 {
					t.Fatalf("rejected request persisted %d jobs", count)
				}
				return
			}
			if err != nil || !decodeCloneResponse(t, value).Fresh {
				t.Fatalf("128-byte requestId rejected: %v %v", value, err)
			}
			value, err = s.Clone(t.Context(), q)
			if err != nil || decodeCloneResponse(t, value).Fresh {
				t.Fatalf("128-byte requestId lost idempotency: %v %v", value, err)
			}
		})
	}
}

func projectCloneListCount(t *testing.T, s *Store, project string) int {
	t.Helper()
	value, err := s.Clone(t.Context(), api.Request{Operation: "clone.list", WorkspaceID: "workspace", ProjectID: project})
	if err != nil {
		t.Fatal(err)
	}
	var records []json.RawMessage
	if err = json.Unmarshal(encode(value), &records); err != nil {
		t.Fatal(err)
	}
	return len(records)
}

func TestLegacyCloneImportPageBoundaryAndAtomicity(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "import-page-boundary")
	records := make([]map[string]any, 101)
	for i := range records {
		records[i] = legacyCloneRecord(p.ID, fmt.Sprintf("page-%03d", i), "queued")
	}
	q := api.Request{Operation: "clone.legacy.import", WorkspaceID: "workspace", Value: encode(records)}
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("101-record page was not rejected: %v", err)
	}
	if count := projectCloneListCount(t, s, p.ID); count != 0 {
		t.Fatalf("oversized page partially imported %d records", count)
	}
	records[99]["RequestSHA256"] = ""
	q.Value = encode(records[:100])
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid last record did not reject its whole page: %v", err)
	}
	if count := projectCloneListCount(t, s, p.ID); count != 0 {
		t.Fatalf("failed page retained %d preceding records", count)
	}
	records[99]["RequestSHA256"] = "digest-page-099"
	q.Value = encode(records[:100])
	if _, err := s.Clone(t.Context(), q); err != nil {
		t.Fatalf("100-record page was rejected: %v", err)
	}
	if count := projectCloneListCount(t, s, p.ID); count != 100 {
		t.Fatalf("100-record page lost records: %d", count)
	}
}
