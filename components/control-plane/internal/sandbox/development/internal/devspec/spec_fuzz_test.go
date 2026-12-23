package devspec

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

var errFuzzInvalid = errors.New("invalid")

func FuzzValidEnvironmentDisplayName(f *testing.F) {
	f.Add("my-workspace")
	f.Add("")
	f.Add("line1\nline2")
	f.Add("line\u2028sep")
	f.Add(strings.Repeat("a", 64))
	f.Fuzz(func(t *testing.T, name string) {
		if !ValidEnvironmentDisplayName(name) {
			return
		}
		if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 63 {
			t.Fatalf("accepted out-of-bounds name %q", name)
		}
		if strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
			t.Fatalf("accepted control char in %q", name)
		}
	})
}

func FuzzDecodeHandle(f *testing.F) {
	f.Add(`{"id":"sb-1"}`)
	f.Add(`{"id":""}`)
	f.Add(`not-json`)
	f.Fuzz(func(t *testing.T, raw string) {
		handle, err := DecodeHandle(raw)
		if err != nil {
			return
		}
		if handle.ID == "" {
			t.Fatal("DecodeHandle returned nil error with empty handle ID")
		}
		encoded, marshalErr := json.Marshal(handle)
		if marshalErr != nil {
			t.Fatalf("marshal decoded handle: %v", marshalErr)
		}
		roundtrip, rtErr := DecodeHandle(string(encoded))
		if rtErr != nil || roundtrip.ID != handle.ID {
			t.Fatalf("roundtrip mismatch: %v %+v != %+v", rtErr, roundtrip, handle)
		}
	})
}

func FuzzDevelopmentEnvironmentID(f *testing.F) {
	f.Add("user-1", "")
	f.Add("user-1", "agent-proposal-"+strings.Repeat("a", 24))
	f.Add("user-1", "onboarding-123e4567-e89b-12d3-a456-426614174000")
	f.Add("user-1", "bad-action")
	f.Fuzz(func(t *testing.T, userID, actionID string) {
		id, err := DevelopmentEnvironmentID(userID, actionID, errFuzzInvalid)
		if err != nil {
			return
		}
		if len(id) != 16 {
			t.Fatalf("unexpected environment id length %d: %q", len(id), id)
		}
		if _, decErr := hex.DecodeString(id); decErr != nil {
			t.Fatalf("non-hex environment id %q: %v", id, decErr)
		}
	})
}
