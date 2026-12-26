package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"testing/fstest"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
)

type CompiledSkill struct {
	Manifest mcpskills.SkillManifest
	Files    map[string][]byte
}

type Catalog struct {
	skills    map[string]CompiledSkill
	order     []string
	manifests []mcpskills.SkillManifest
	embedded  fstest.MapFS
}

const mcpMappingNotice = "\n> **MCP Execution Mode**: Do not shell out to `lark-cli`. Invoke flat MCP tool `lark_<service>_<verb>` directly for `lark-cli <service> +<verb>` (replace `-`/`.` with `_`), passing each `--flag-name` as its `flag_name` JSON argument. Caller identity (user OBO or bound bot app) is enforced automatically by Fusion; do not pass `--as`. Pass optional `connection_id` only in user mode when multiple accounts exist. For APIs without a dedicated tool, call `lark_api_schema` and `lark_api_call`.\n"

func BuildCatalog() *Catalog {
	c := &Catalog{
		skills:   make(map[string]CompiledSkill),
		embedded: fstest.MapFS{},
	}
	for _, bundle := range systemskills.Bundles() {
		if !allowedBundle(bundle.Name) {
			continue
		}
		compiled := CompiledSkill{
			Manifest: mcpskills.SkillManifest{
				Name:        bundle.Name,
				Description: "Official Lark skill " + bundle.Name,
				Version:     bundle.Version,
				Resources:   make([]mcpskills.ResourceDescriptor, 0, len(bundle.Files)),
			},
			Files: make(map[string][]byte, len(bundle.Files)),
		}
		for _, file := range bundle.Files {
			if !allowedSkillPath(file.Path) {
				continue
			}
			content := rewriteContent(file.Path, file.Content)
			compiled.Files[file.Path] = content
			c.embedded[path.Join(bundle.Name, file.Path)] = &fstest.MapFile{
				Data: content,
				Mode: 0o444,
			}
			sum := sha256.Sum256(content)
			compiled.Manifest.Resources = append(compiled.Manifest.Resources, mcpskills.ResourceDescriptor{
				URI:       fmt.Sprintf("skill://%s/%s", bundle.Name, file.Path),
				Path:      file.Path,
				MediaType: mediaTypeForPath(file.Path),
				SHA256:    hex.EncodeToString(sum[:]),
				Size:      int64(len(content)),
			})
			if len(compiled.Manifest.Resources) >= mcpskills.MaxSkillFiles {
				break
			}
		}
		if len(compiled.Manifest.Resources) == 0 {
			continue
		}
		sort.Slice(compiled.Manifest.Resources, func(i, j int) bool {
			return compiled.Manifest.Resources[i].URI < compiled.Manifest.Resources[j].URI
		})
		c.skills[bundle.Name] = compiled
		c.order = append(c.order, bundle.Name)
	}
	sort.Strings(c.order)
	for _, name := range c.order {
		c.manifests = append(c.manifests, c.skills[name].Manifest)
	}
	return c
}

func allowedBundle(name string) bool {
	if name == "lark-apps" {
		return false
	}
	return strings.HasPrefix(name, "lark-") || name == "skymythos-connector-authorization"
}

func allowedSkillPath(rel string) bool {
	return rel == "SKILL.md" || strings.HasPrefix(rel, "references/") || strings.HasPrefix(rel, "routes/") || strings.HasPrefix(rel, "scenes/")
}

func rewriteContent(rel string, raw []byte) []byte {
	text := string(raw)
	text = strings.ReplaceAll(text, "`--as bot`", "session identity (enforced by Fusion)")
	text = strings.ReplaceAll(text, " --as bot", "")
	text = strings.ReplaceAll(text, "--as=bot", "")
	text = strings.ReplaceAll(text, "--as bot", "")
	if rel != "SKILL.md" {
		return []byte(text)
	}
	text = stripBinsRequirement(text)
	return []byte(injectMappingHeader(text))
}

func stripBinsRequirement(text string) string {
	if !strings.HasPrefix(text, "---\n") {
		return text
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return text
	}
	fmEnd := 4 + end
	return stripFrontmatterBins(text[:fmEnd]) + text[fmEnd:]
}

func stripFrontmatterBins(frontmatter string) string {
	fmLines := strings.Split(frontmatter, "\n")
	filtered := make([]string, 0, len(fmLines))
	for _, line := range fmLines {
		trimmed := strings.TrimSpace(line)
		if isBinsFrontmatterLine(trimmed) || (trimmed == "requires:" && hasNextBinsLine(fmLines, line)) {
			continue
		}
		filtered = append(filtered, line)
	}
	return strings.Join(filtered, "\n")
}

func isBinsFrontmatterLine(trimmed string) bool {
	if trimmed == "bins: [\"lark-cli\"]" || trimmed == "bins: ['lark-cli']" || trimmed == "- lark-cli" {
		return true
	}
	return strings.Contains(trimmed, "requires.bins") || strings.Contains(trimmed, "[\"lark-cli\"]")
}

func hasNextBinsLine(lines []string, target string) bool {
	for i, line := range lines {
		if line == target && i+1 < len(lines) && strings.Contains(lines[i+1], "lark-cli") {
			return true
		}
	}
	return false
}

func injectMappingHeader(text string) string {
	if !strings.HasPrefix(text, "---\n") {
		return mcpMappingNotice + "\n" + text
	}
	end := strings.Index(text[4:], "\n---\n")
	if end < 0 {
		return mcpMappingNotice + "\n" + text
	}
	split := 4 + end + len("\n---\n")
	return text[:split] + mcpMappingNotice + text[split:]
}

func mediaTypeForPath(rel string) string {
	switch path.Ext(strings.ToLower(rel)) {
	case ".md":
		return "text/markdown"
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "application/yaml"
	default:
		return "text/plain"
	}
}

func (c *Catalog) EmbeddedFS() fs.FS {
	return c.embedded
}

func (c *Catalog) Names() []string {
	return append([]string(nil), c.order...)
}

func (c *Catalog) Manifests() []mcpskills.SkillManifest {
	out := make([]mcpskills.SkillManifest, len(c.manifests))
	copy(out, c.manifests)
	return out
}

func (c *Catalog) Read(skillName, relPath string) ([]byte, string, bool) {
	skillName = strings.TrimSpace(skillName)
	relPath = strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(relPath)), "/")
	if relPath == "" || relPath == "." {
		relPath = "SKILL.md"
	}
	skill, ok := c.skills[skillName]
	if !ok {
		return nil, "", false
	}
	content, ok := skill.Files[relPath]
	if !ok {
		return nil, "", false
	}
	return append([]byte(nil), content...), mediaTypeForPath(relPath), true
}

func (c *Catalog) ReadURI(rawURI string) ([]byte, string, bool) {
	trimmed, ok := strings.CutPrefix(strings.TrimSpace(rawURI), "skill://")
	if !ok {
		return nil, "", false
	}
	skillName, relPath, _ := strings.Cut(trimmed, "/")
	return c.Read(skillName, relPath)
}
