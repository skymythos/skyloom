package dagrun

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"
)

func FuzzResumeDirectiveValidateAndFilename(f *testing.F) {
	f.Add("dir-1", "stage-a", "user-1", "resume work", "notes.md", "# Notes")
	f.Add("", "stage-a", "user-1", "", "../escape.md", "body")
	f.Add("dir-2", "stage-b", "user-2", "ok", `sub\file.md`, "md")
	f.Add("dir-3", "stage-c", "user-3", "", ".", "")

	f.Fuzz(func(t *testing.T, id, target, creator, text, filename, markdown string) {
		if strings.ContainsAny(filename, `/\`) || filename == "." || filename == ".." || filename == "" {
			if isValidDirectiveFilename(filename) {
				t.Fatalf("isValidDirectiveFilename(%q) = true, want false", filename)
			}
		}

		var textSHA string
		if text != "" {
			textSHA = fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
		}
		var mdSHA string
		if markdown != "" {
			mdSHA = fmt.Sprintf("%x", sha256.Sum256([]byte(markdown)))
		}
		directive := ResumeDirective{
			ID:               id,
			TargetWorkNodeID: target,
			Text:             text,
			TextSHA256:       textSHA,
			TextSize:         int64(len([]byte(text))),
			Markdown:         markdown,
			MarkdownSHA256:   mdSHA,
			MarkdownSize:     int64(len([]byte(markdown))),
			Filename:         filename,
			CreatedBy:        creator,
			CreatedAt:        time.Unix(1700000000, 0).UTC(),
		}
		_ = directive.Validate(target)
		_ = directive.Validate(target + "-other")
	})
}
