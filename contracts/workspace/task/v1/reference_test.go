package taskworkspace

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func referenceFixture(content string) Reference {
	digest := sha256.Sum256([]byte(content))
	return Reference{
		Target: Scope{WorkspaceID: "w", TaskID: "t", WorkNodeID: "code", Attempt: 1, ExecutionGeneration: 2, RuntimeGeneration: 3},
		Area:   "code", Path: "src/main.go", Revision: strings.Repeat("a", 64), Content: content,
		SHA256: hex.EncodeToString(digest[:]),
	}
}

func TestReferenceValidRejectsInvalidFields(t *testing.T) {
	base := referenceFixture("source")
	cases := map[string]func(*Reference){
		"incomplete target":                 func(r *Reference) { r.Target.Attempt = 0 },
		"unknown area":                      func(r *Reference) { r.Area = "root" },
		"absolute path":                     func(r *Reference) { r.Path = "/etc/passwd" },
		"unclean path":                      func(r *Reference) { r.Path = "src/../main.go" },
		"long path":                         func(r *Reference) { r.Path = strings.Repeat("a", 4097) },
		"bad revision":                      func(r *Reference) { r.Revision = "not-a-revision" },
		"bad digest":                        func(r *Reference) { r.SHA256 = strings.ToUpper(r.SHA256) },
		"content over per-reference budget": func(r *Reference) { r.Content = strings.Repeat("x", (24<<10)+1) },
		"negative start line":               func(r *Reference) { r.StartLine = -1 },
		"unpaired lines":                    func(r *Reference) { r.StartLine = 1 },
		"reversed lines":                    func(r *Reference) { r.StartLine, r.EndLine = 4, 3 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			value := base
			mutate(&value)
			if value.Valid() {
				t.Fatal("invalid reference accepted")
			}
		})
	}
	if !base.Valid() {
		t.Fatal("valid reference rejected")
	}
}

func TestValidateReferencesBindsTargetAndEnforcesAggregateBudgets(t *testing.T) {
	base := referenceFixture(strings.Repeat("x", 8<<10))
	valid := make([]Reference, 8)
	for i := range valid {
		valid[i] = base
		valid[i].Path = "src/" + strings.Repeat("x", i) + "main.go"
	}
	if !ValidateReferences(valid, base.Target) {
		t.Fatal("eight references at the 64 KiB aggregate limit rejected")
	}
	if ValidateReferences(append(valid, base), base.Target) {
		t.Fatal("more than eight references accepted")
	}
	tooLarge := append([]Reference(nil), valid...)
	tooLarge[7].Content = strings.Repeat("x", (8<<10)+1)
	digest := sha256.Sum256([]byte(tooLarge[7].Content))
	tooLarge[7].SHA256 = hex.EncodeToString(digest[:])
	if ValidateReferences(tooLarge, base.Target) {
		t.Fatal("aggregate content over 64 KiB accepted")
	}
	wrongTarget := base.Target
	wrongTarget.Attempt++
	if ValidateReferences([]Reference{base}, wrongTarget) {
		t.Fatal("reference from a different stage attempt accepted")
	}
}
