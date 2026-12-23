package conversationworkspace

import (
	"strings"
	"testing"
)

func TestValidCloneProgressLinesFiltersMalformedAndCapsCount(t *testing.T) {
	validTime := "2026-11-15T14:22:01Z"
	lines := []RepositoryCloneProgressLine{
		{Stage: "connecting", Text: "Cloning into 'fusion-harness'...", Done: true, UpdatedAt: validTime},
		{Stage: "unknown_stage", Text: "Bad stage", UpdatedAt: validTime},
		{Stage: "receiving", Text: "", UpdatedAt: validTime},
		{Stage: "receiving", Text: strings.Repeat("a", 257), UpdatedAt: validTime},
		{Stage: "receiving", Text: "Receiving \x1b[31mobjects", UpdatedAt: validTime},
		{Stage: "receiving", Text: "包含中文控制行", UpdatedAt: validTime},
		{Stage: "receiving", Text: "Line\nBreak", UpdatedAt: validTime},
		{Stage: "receiving", Text: "Receiving objects: 101%", Percent: new(101), UpdatedAt: validTime},
		{Stage: "receiving", Text: "Receiving objects: -1%", Percent: new(-1), UpdatedAt: validTime},
		{Stage: "receiving", Text: "Receiving objects:  42%", UpdatedAt: "not-a-timestamp"},
		{Stage: "receiving", Text: "Receiving objects:  73% (1482/2031), 28.40 MiB | 12.10 MiB/s", Percent: new(73), UpdatedAt: "2026-11-15T14:22:03.5Z"},
	}

	got := validCloneProgress([]RepositoryCloneProgress{
		{ID: "job-1", Path: "repositories/repo-0123456789abcdef/app", Stage: "receiving", Percent: new(73), Lines: lines},
		{ID: "job-bad-stage", Path: "repositories/app", Stage: "bad_stage", Lines: lines},
	})
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1: %#v", len(got), got)
	}
	if len(got[0].Lines) != 2 {
		t.Fatalf("len(Lines) = %d, want 2: %#v", len(got[0].Lines), got[0].Lines)
	}
	if got[0].Lines[0].Stage != "connecting" || !got[0].Lines[0].Done {
		t.Fatalf("Lines[0] = %#v", got[0].Lines[0])
	}
	if got[0].Lines[1].Percent == nil || *got[0].Lines[1].Percent != 73 {
		t.Fatalf("Lines[1] = %#v", got[0].Lines[1])
	}
}

func TestValidCloneProgressLinesTruncatesToSixteenAndDropsAllInvalid(t *testing.T) {
	many := make([]RepositoryCloneProgressLine, 20)
	for index := range many {
		many[index] = RepositoryCloneProgressLine{
			Stage:     "receiving",
			Text:      "Receiving objects:  50% (5/10)",
			Percent:   new(50),
			UpdatedAt: "2026-11-15T14:22:03Z",
		}
	}
	got := validCloneProgress([]RepositoryCloneProgress{
		{ID: "job-cap", Path: "repositories/app", Stage: "receiving", Percent: new(50), Lines: many},
		{ID: "job-empty", Path: "repositories/app", Stage: "connecting", Lines: []RepositoryCloneProgressLine{{Stage: "bad", Text: "x", UpdatedAt: "2026-11-15T14:22:03Z"}}},
	})
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2", len(got))
	}
	if len(got[0].Lines) != 16 {
		t.Fatalf("len(got[0].Lines) = %d, want 16", len(got[0].Lines))
	}
	if got[1].Lines != nil {
		t.Fatalf("got[1].Lines = %#v, want nil", got[1].Lines)
	}
}
