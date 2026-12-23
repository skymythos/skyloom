package chatbridge

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

type chatBundleStub struct {
	request capabilityregistry.ReleaseBundleRequest
	bundle  *capabilityregistry.InstallableSkillBundle
	err     error
}

func (s *chatBundleStub) GetInstallableSkillBundle(_ context.Context, _ identity.Principal, q capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error) {
	s.request = q
	if s.bundle != nil {
		return *s.bundle, s.err
	}
	return capabilityregistry.InstallableSkillBundle{Name: "真实技能", SHA256: strings.Repeat("f", 64), Files: []skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("已发布正文")},
		{Path: "references/contract.md", Mode: 0o644, Content: []byte("冻结引用")},
		{Path: "scripts/check.sh", Mode: 0o755, Content: []byte("#!/bin/sh\nexit 0\n")},
		{Path: "assets/data.bin", Mode: 0o644, Content: []byte{0xff, 0x00}},
	}}, s.err
}

func TestChatSkillReferenceResolvesVersionAndDiscardsClientContent(t *testing.T) {
	t.Parallel()
	stub := &chatBundleStub{}
	r := ChatSkillResolver{Registry: stub}
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	refs := []workspaceagent.SkillReference{{CapabilityID: "skill-1", ReleaseVersion: "1.2.3", Name: "伪造名称", Content: "伪造正文", Digest: "forged", Files: []api.InstructionFile{{Path: "forged", Content: []byte("forged")}}}}
	got, err := r.ResolveChatSkills(t.Context(), p, "workspace-a", refs)
	if err != nil || len(got) != 1 || got[0].Content != "已发布正文" || got[0].Name != "真实技能" || stub.request.Version != "1.2.3" {
		t.Fatalf("resolution %+v %v", got, err)
	}
	if got[0].Digest != strings.Repeat("f", 64) || len(got[0].Files) != 4 || !got[0].Files[2].Executable || got[0].Files[3].Content[0] != 0xff {
		t.Fatalf("incomplete published snapshot: %+v", got)
	}
	stub.err = errors.New("private release")
	if _, err = r.ResolveChatSkills(t.Context(), p, "workspace-a", refs); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("unavailable %v", err)
	}
	stub.err = nil
	if _, err = r.ResolveChatSkills(t.Context(), p, "workspace-a", append(refs, refs...)); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("duplicate refs %v", err)
	}
}

func TestChatSkillSnapshotCopiesAllFilesAndModes(t *testing.T) {
	t.Parallel()
	stub := &chatBundleStub{}
	bundle, _ := stub.GetInstallableSkillBundle(t.Context(), identity.Principal{}, capabilityregistry.ReleaseBundleRequest{})
	stub.bundle = &bundle
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	got, err := (ChatSkillResolver{Registry: stub}).ResolveChatSkills(t.Context(), p, "workspace", []workspaceagent.SkillReference{{CapabilityID: "skill", ReleaseVersion: "1.0.0"}})
	if err != nil {
		t.Fatal(err)
	}
	bundle.Files[1].Content[0] = 'x'
	if string(got[0].Files[1].Content) != "冻结引用" || got[0].Files[1].Executable || !got[0].Files[2].Executable {
		t.Fatal("snapshot aliases registry files or loses executable metadata")
	}
}

func TestChatSkillResolverRejectsUnsafeOrIncompleteBundles(t *testing.T) {
	t.Parallel()
	for _, file := range []skillbundle.File{
		{Path: "../outside", Mode: 0o644}, {Path: "/outside", Mode: 0o644},
		{Path: "references/../outside", Mode: 0o644}, {Path: "refs\\outside", Mode: 0o644},
		{Path: "linked", Mode: fs.ModeSymlink | 0o755}, {Path: "pipe", Mode: fs.ModeNamedPipe},
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("duplicate")},
	} {
		t.Run(file.Path, func(t *testing.T) {
			bundle := capabilityregistry.InstallableSkillBundle{Files: []skillbundle.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("body")}, file}}
			_, _, err := freezeChatSkill(workspaceagent.SkillReference{}, bundle)
			if !errors.Is(err, workspaceagent.ErrInvalid) {
				t.Fatalf("unsafe bundle accepted: %v", err)
			}
		})
	}
	for _, files := range [][]skillbundle.File{
		nil, {{Path: "SKILL.md", Mode: 0o644, Content: []byte(" ")}},
		{{Path: "SKILL.md", Mode: 0o644, Content: []byte{0xff}}},
		{{Path: "SKILL.md", Mode: 0o644, Content: []byte(strings.Repeat("a", (128<<10)+1))}},
	} {
		if _, _, err := freezeChatSkill(workspaceagent.SkillReference{}, capabilityregistry.InstallableSkillBundle{Files: files}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("incomplete bundle accepted: %v", err)
		}
	}
}

func TestChatSkillResolverBudgetsTheCompletePackageAndCancels(t *testing.T) {
	t.Parallel()
	bundle := capabilityregistry.InstallableSkillBundle{Files: []skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("body")},
		{Path: "references/large.bin", Mode: 0o644, Content: make([]byte, 600<<10)},
	}}
	r := ChatSkillResolver{Registry: &chatBundleStub{bundle: &bundle}}
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	refs := []workspaceagent.SkillReference{{CapabilityID: "one", ReleaseVersion: "1.0.0"}, {CapabilityID: "two", ReleaseVersion: "1.0.0"}}
	if _, err := r.ResolveChatSkills(t.Context(), p, "workspace", refs); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("aggregate package budget: %v", err)
	}
	bundle.Files[1].Content = make([]byte, 1<<20)
	if _, err := r.ResolveChatSkills(t.Context(), p, "workspace", refs[:1]); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("single package budget: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.ResolveChatSkills(ctx, p, "workspace", refs[:1]); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled snapshot resolved: %v", err)
	}
}

func TestChatSkillResolverRejectsScopeAndSelection(t *testing.T) {
	t.Parallel()
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}
	r := ChatSkillResolver{Registry: &chatBundleStub{}}
	for _, refs := range [][]workspaceagent.SkillReference{
		{{CapabilityID: "", ReleaseVersion: "1.0.0"}}, {{CapabilityID: "one", ReleaseVersion: " "}}, make([]workspaceagent.SkillReference, 9),
	} {
		if _, err := r.ResolveChatSkills(t.Context(), p, "workspace", refs); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid selection: %v", err)
		}
	}
	if _, err := r.ResolveChatSkills(t.Context(), p, "foreign", nil); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("foreign workspace: %v", err)
	}
	if _, err := (ChatSkillResolver{}).ResolveChatSkills(t.Context(), p, "workspace", nil); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("missing Registry: %v", err)
	}
}
