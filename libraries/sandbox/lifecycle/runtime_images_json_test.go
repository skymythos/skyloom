package sandbox

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRuntimeImagesDecodeLegacyUpgradeJournal(t *testing.T) {
	for _, test := range []struct{ name, raw, revision string }{
		{"default", `{"runnerImage":"runner","homeInitImage":"init"}`, "RuntimeDefault"},
		{"old profile", `{"writerSeccompProfile":"fusion/writer-old.json","resourceUid":"old"}`, "Localhost:fusion/writer-old.json"},
		{"current", `{"runtimeIsolationRevision":"RuntimeDefault","runnerImage":"runner"}`, "RuntimeDefault"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var value DevelopmentRuntimeImages
			if err := json.Unmarshal([]byte(test.raw), &value); err != nil {
				t.Fatal(err)
			}
			if value.RuntimeIsolationRevision != test.revision {
				t.Fatalf("revision=%q", value.RuntimeIsolationRevision)
			}
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "writerSeccompProfile") {
				t.Fatalf("obsolete configuration emitted: %s", data)
			}
			var roundtrip DevelopmentRuntimeImages
			if err = json.Unmarshal(data, &roundtrip); err != nil || roundtrip != value {
				t.Fatalf("roundtrip=%+v err=%v", roundtrip, err)
			}
		})
	}
}

func TestRuntimeImagesRejectConflictingJournalProjection(t *testing.T) {
	var value DevelopmentRuntimeImages
	for _, raw := range []string{
		`{`,
		`{"writerSeccompProfile":42}`,
		`{"writerSeccompProfile":"fusion/old.json","runtimeIsolationRevision":"RuntimeDefault"}`,
	} {
		if err := json.Unmarshal([]byte(raw), &value); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
