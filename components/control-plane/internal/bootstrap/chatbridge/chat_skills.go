package chatbridge

import (
	"context"
	"errors"
	"path"
	"strings"
	"unicode/utf8"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type ChatSkillBundles interface {
	GetInstallableSkillBundle(context.Context, identity.Principal, capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error)
}
type ChatSkillResolver struct {
	Registry    ChatSkillBundles
	Marketplace ChatSkillBundles
}

func (r ChatSkillResolver) ResolveChatSkills(ctx context.Context, p identity.Principal, workspaceID string, refs []workspaceagent.SkillReference) ([]workspaceagent.SkillReference, error) {
	if len(refs) > 8 || r.Registry == nil || !p.CanAccessWorkspace(workspaceID) {
		return nil, workspaceagent.ErrInvalid
	}
	result := make([]workspaceagent.SkillReference, 0, len(refs))
	seen := map[string]bool{}
	size := 0
	for _, ref := range refs {
		frozen, bytes, err := r.resolveSkillRef(ctx, p, workspaceID, ref, seen)
		if err != nil {
			return nil, err
		}
		size += bytes
		if size > 1<<20 {
			return nil, workspaceagent.ErrInvalid
		}
		result = append(result, frozen)
	}
	return result, nil
}

func (r ChatSkillResolver) resolveSkillRef(ctx context.Context, p identity.Principal, workspaceID string, ref workspaceagent.SkillReference, seen map[string]bool) (workspaceagent.SkillReference, int, error) {
	if err := ctx.Err(); err != nil {
		return workspaceagent.SkillReference{}, 0, err
	}
	if strings.TrimSpace(ref.CapabilityID) == "" || strings.TrimSpace(ref.ReleaseVersion) == "" || seen[ref.CapabilityID] {
		return workspaceagent.SkillReference{}, 0, workspaceagent.ErrInvalid
	}
	seen[ref.CapabilityID] = true
	bundle, err := r.bundle(ctx, p, capabilityregistry.ReleaseBundleRequest{WorkspaceID: workspaceID, CapabilityID: ref.CapabilityID, Version: ref.ReleaseVersion})
	if err != nil {
		return workspaceagent.SkillReference{}, 0, workspaceagent.ErrCapabilityUnavailable
	}
	return freezeChatSkill(ref, bundle)
}

func (r ChatSkillResolver) bundle(ctx context.Context, p identity.Principal, request capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error) {
	if r.Marketplace != nil {
		bundle, err := r.Marketplace.GetInstallableSkillBundle(ctx, p, request)
		if !errors.Is(err, assetlibrary.ErrNotFound) {
			return bundle, err
		}
	}
	return r.Registry.GetInstallableSkillBundle(ctx, p, request)
}

func freezeChatSkill(ref workspaceagent.SkillReference, bundle capabilityregistry.InstallableSkillBundle) (workspaceagent.SkillReference, int, error) {
	result := workspaceagent.SkillReference{CapabilityID: ref.CapabilityID, ReleaseVersion: ref.ReleaseVersion, Name: bundle.Name, Digest: bundle.SHA256}
	seen := map[string]bool{}
	size := 0
	for _, file := range bundle.Files {
		if file.Mode.IsDir() {
			continue
		}
		if !file.Mode.IsRegular() || !validChatSkillPath(file.Path) || seen[file.Path] {
			return result, 0, workspaceagent.ErrInvalid
		}
		seen[file.Path] = true
		size += len(file.Content)
		if size > 1<<20 {
			return result, 0, workspaceagent.ErrInvalid
		}
		result.Files = append(result.Files, api.InstructionFile{Path: file.Path, Content: append([]byte(nil), file.Content...), Executable: file.Mode.Perm()&0o111 != 0})
		if file.Path == "SKILL.md" && utf8.Valid(file.Content) {
			result.Content = string(file.Content)
		}
	}
	if !validChatSkillBody(result.Content) {
		return result, 0, workspaceagent.ErrInvalid
	}
	return result, size, nil
}

func validChatSkillBody(content string) bool {
	return strings.TrimSpace(content) != "" && len(content) <= 128<<10
}

func validChatSkillPath(value string) bool {
	return value != "" && value != "." && value != ".." && path.Clean(value) == value && !path.IsAbs(value) && !strings.HasPrefix(value, "../") && !strings.ContainsAny(value, "\\\x00\r\n")
}
