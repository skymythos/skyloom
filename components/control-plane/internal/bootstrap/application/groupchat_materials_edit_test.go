package application

import (
	"context"
	"errors"
	"testing"

	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

type materialEditorFake struct {
	requests  []material.ImportRequest
	err       error
	malformed bool
}

func (f *materialEditorFake) ImportConversationMaterial(_ context.Context, _ iam.Principal, q material.ImportRequest) (material.ImportResult, error) {
	f.requests = append(f.requests, q)
	result := material.ImportResult{Path: "inputs/group-materials/" + q.InputID + "/" + q.AttachmentID + q.Extension, ContentDigest: q.ContentDigest, State: "created"}
	if f.malformed {
		result.State = ""
	}
	return result, f.err
}
func materialImportFixture() (materialFileImport, *materialEditorFake) {
	f := &materialEditorFake{}
	q := groupmaterials.Scope{OwnerID: "owner", WorkspaceID: "ws", ConversationID: "conv", ExecutionID: "execution"}
	return newMaterialFileImport(f, iam.Principal{SubjectID: "owner"}, q, "input"), f
}
func TestMaterialImportUsesDedicatedPreparation(t *testing.T) {
	t.Parallel()
	m, f := materialImportFixture()
	for range 2 {
		if err := m.upload(t.Context(), "inputs/group-materials/input/file.pdf", []byte("raw")); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.requests) != 2 || f.requests[0] != f.requests[1] {
		t.Fatal(f.requests)
	}
	q := f.requests[0]
	if q.WorkspaceID != "ws" || q.ConversationID != "conv" || q.InputID != "input" || q.AttachmentID != "file" || q.Extension != ".pdf" || q.ContentDigest == "" {
		t.Fatal(q)
	}
}
func TestMaterialImportFailureAndRevocation(t *testing.T) {
	t.Parallel()
	m, f := materialImportFixture()
	for _, failure := range []error{workspace.ErrConflict, workspace.ErrUnavailable, workspace.ErrForbidden} {
		f.err = failure
		err := m.upload(t.Context(), "inputs/group-materials/input/file.pdf", []byte("raw"))
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
	}
	f.err = nil
	f.malformed = true
	if err := m.upload(t.Context(), "inputs/group-materials/input/file.pdf", []byte("raw")); !errors.Is(err, groups.ErrWaitingContext) {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), groupExecutionAuthorityKey{}, groupExecutionAuthority(func(context.Context, string) error { return groups.ErrForbidden }))
	before := len(f.requests)
	if err := m.upload(ctx, "inputs/group-materials/input/file.pdf", nil); !errors.Is(err, groups.ErrForbidden) || len(f.requests) != before {
		t.Fatal(err)
	}
	if err := m.upload(t.Context(), "inputs/other/file", nil); !errors.Is(err, groups.ErrInvalid) {
		t.Fatal(err)
	}
	if materialEditError(nil) != nil {
		t.Fatal("nil became error")
	}
}
