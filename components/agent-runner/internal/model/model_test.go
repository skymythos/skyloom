package model

import (
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"testing"
)

func TestModelClonesIsolateFrozenLocalCLIIdentity(t *testing.T) {
	original := &executionmanifest.LocalCLISelection{ProfileID: "profile", ProfileRevision: "frozen"}
	ref := Ref{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: original}.Clone()
	resolved := Resolved{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: original}.Clone()
	original.ProfileRevision = "caller-mutated"
	if ref.LocalCLI.ProfileRevision != "frozen" || resolved.LocalCLI.ProfileRevision != "frozen" {
		t.Fatal("input mutation changed frozen model")
	}
	ref.LocalCLI.ProfileID = "ref-mutated"
	resolved.LocalCLI.ProfileID = "resolved-mutated"
	if original.ProfileID != "profile" {
		t.Fatal("clone mutation changed caller model")
	}
	if (Ref{}).Clone().LocalCLI != nil || (Resolved{}).Clone().LocalCLI != nil {
		t.Fatal("platform model gained a local selection")
	}
}
