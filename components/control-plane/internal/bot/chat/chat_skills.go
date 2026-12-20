package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// SkillReference 的正文和完整文件均由服务端已授权发布包置换，客户端只选择 ID 与版本。
type SkillReference struct {
	CapabilityID   string                `json:"capabilityId"`
	ReleaseVersion string                `json:"releaseVersion"`
	Name           string                `json:"name,omitempty"`
	Content        string                `json:"content,omitempty"`
	Digest         string                `json:"digest,omitempty"`
	Files          []api.InstructionFile `json:"files,omitempty"`
}
type SkillReferenceResolver interface {
	ResolveChatSkills(context.Context, identity.Principal, string, []SkillReference) ([]SkillReference, error)
}

func (a *Application) SetSkillReferenceResolver(resolver SkillReferenceResolver) error {
	if resolver == nil {
		return ErrInvalid
	}
	a.skills = resolver
	return nil
}
func sameSkillReferences(a, b []SkillReference) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].CapabilityID != b[i].CapabilityID || a[i].ReleaseVersion != b[i].ReleaseVersion {
			return false
		}
	}
	return true
}
func cloneSkillReferences(refs []SkillReference) []SkillReference {
	if refs == nil {
		return nil
	}
	cloned := append([]SkillReference(nil), refs...)
	for index := range cloned {
		cloned[index].Files = cloneInstructionFiles(refs[index].Files)
	}
	return cloned
}

func cloneInstructionFiles(files []api.InstructionFile) []api.InstructionFile {
	if files == nil {
		return nil
	}
	cloned := append([]api.InstructionFile(nil), files...)
	for index := range cloned {
		cloned[index].Content = append([]byte(nil), files[index].Content...)
	}
	return cloned
}

func selectedSkillInstructions(snapshot *InstructionSnapshot, refs []SkillReference, captured time.Time) *InstructionSnapshot {
	result := cloneInstructions(snapshot)
	selectedIDs := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if len(ref.Files) > 0 && ref.CapabilityID != "" {
			selectedIDs[ref.CapabilityID] = true
		}
	}
	if result != nil && len(selectedIDs) > 0 {
		filtered := result.Sources[:0]
		for _, source := range result.Sources {
			if source.Kind == "installed_skill" && selectedIDs[source.ID] {
				continue
			}
			filtered = append(filtered, source)
		}
		result.Sources = filtered
	}
	for _, ref := range refs {
		if len(ref.Files) == 0 {
			continue
		}
		if result == nil {
			result = &InstructionSnapshot{CapturedAt: captured}
		}
		result.Sources = append(result.Sources, InstructionSource{
			Kind: "selected_skill", ID: ref.CapabilityID, Name: ref.Name, Version: ref.ReleaseVersion,
			Digest: ref.Digest, Enabled: true, Files: cloneInstructionFiles(ref.Files),
			Content: "用户显式选择的工作方法参考；使用时读取本轮冻结文件，不授予工具、权限或授权。",
		})
	}
	return result
}

func skillReferencesJSON(refs []SkillReference) []byte {
	if refs == nil {
		return []byte(`[]`)
	}
	value, _ := json.Marshal(refs)
	return value
}
func skillRequestDigest(base string, refs []SkillReference) string {
	if len(refs) == 0 {
		return base
	}
	identities := make([]SkillReference, len(refs))
	for i, r := range refs {
		identities[i] = SkillReference{CapabilityID: r.CapabilityID, ReleaseVersion: r.ReleaseVersion}
	}
	sum := sha256.Sum256(append([]byte(base), skillReferencesJSON(identities)...))
	return hex.EncodeToString(sum[:])
}
