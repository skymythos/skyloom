package localimport

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func put(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestScanAndWriteSafety(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, "custom-codex")
	claude := filepath.Join(home, "custom-claude")
	put(t, filepath.Join(codex, "AGENTS.md"), "user instructions")
	put(t, filepath.Join(home, "project", "AGENTS.md"), "PROJECT_SECRET")
	put(t, filepath.Join(claude, "projects", "example", "CLAUDE.md"), "PROJECT_SECRET")
	put(t, filepath.Join(codex, "skills", "good", "SKILL.md"), "---\nname: good\ndescription: Test skill\n---\nHello\n")
	put(t, filepath.Join(codex, "skills", "good", "references", "guide.md"), "guide")
	put(t, filepath.Join(codex, "skills", ".system", "hidden", "SKILL.md"), "SYSTEM_SECRET")
	put(t, filepath.Join(codex, "config.toml"), `[mcp_servers.remote]
url = "https://user:URL_SECRET@example.com/path/SECRET?token=QUERY_SECRET#FRAGMENT_SECRET"
http_headers = { Authorization = "Bearer HEADER_SECRET" }
env_http_headers = { X_API_Key = "HEADER_ENV_REFERENCE_SECRET", Authorization = "OTHER_REFERENCE_SECRET" }
bearer_token_env_var = "BEARER_ENV_REFERENCE_SECRET"
[mcp_servers.bad]
command = "sh"
args = ["-c", "ARG_SECRET"]
env = { API_KEY = "ENV_SECRET" }
[mcp_servers.good]
command = "npx"
args = ["@scope/server"]
`)
	put(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"remote2":{"type":"sse","url":"https://example.org/sse?key=CLAUDE_SECRET","headers":{"Authorization":"Bearer BEARER_SECRET"},"oauth":{"clientSecret":"OAUTH_SECRET"}}},"projects":{"x":{"mcpServers":{"secret":{"command":"PROJECT_SECRET"}}}}}`)
	if err := os.Symlink(filepath.Join(home, "project"), filepath.Join(codex, "skills", "link")); err != nil {
		t.Fatal(err)
	}
	m, err := Scan(Paths{Home: home, Codex: codex, Claude: claude})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"PROJECT_SECRET", "SYSTEM_SECRET", "URL_SECRET", "QUERY_SECRET", "FRAGMENT_SECRET", "HEADER_SECRET", "ARG_SECRET", "ENV_SECRET", "CLAUDE_SECRET", "BEARER_SECRET", "OAUTH_SECRET", "HEADER_ENV_REFERENCE_SECRET", "OTHER_REFERENCE_SECRET", "BEARER_ENV_REFERENCE_SECRET"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("leaked %s", secret)
		}
	}
	if len(m.Items) != 6 {
		t.Fatalf("items: %+v", m.Items)
	}
	for _, i := range m.Items {
		if i.Kind == "skill" && (len(i.Files) != 2 || i.Files[0] != "SKILL.md" || i.Files[1] != "references/guide.md") {
			t.Fatalf("skill files: %+v", i.Files)
		}
		if i.Name == "remote" {
			if i.MCP.URL != "https://example.com" || len(i.MCP.BearerHeaderNames) != 1 || len(i.MCP.QueryNames) != 1 || len(i.MCP.HeaderNames) != 2 || i.MCP.HeaderNames[1] != "X_API_Key" {
				t.Fatalf("remote: %+v", i.MCP)
			}
		}
		if i.Name == "bad" && i.MCP.Command != "" {
			t.Fatal("unsafe command exported")
		}
		if i.Name == "good" && i.Kind == "mcp" && (i.MCP.Command != "npx" || len(i.MCP.Args) != 1) {
			t.Fatal("safe command lost")
		}
	}
	out := filepath.Join(home, "out.zip")
	if err := Write(out, m); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mode: %v %v", info, err)
	}
	if err := Write(out, m); err == nil {
		t.Fatal("overwrote output")
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	if len(z.File) != 1 || z.File[0].Name != "manifest.json" || z.File[0].Method != zip.Store {
		t.Fatal("invalid zip")
	}
}
func TestUnsafeSkillAndInvalidConfig(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, "codex")
	skill := filepath.Join(codex, "skills", "bad")
	put(t, filepath.Join(skill, "SKILL.md"), "---\nname: bad\ndescription: Test\n---\n")
	if err := os.Symlink(filepath.Join(home, "secret"), filepath.Join(skill, "link")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(codex, "config.toml"), "[[[invalid")
	m, err := Scan(Paths{Home: home, Codex: codex, Claude: filepath.Join(home, "claude")})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Items) != 0 || len(m.Warnings) < 2 {
		t.Fatalf("%+v", m)
	}
	if strings.Contains(strings.Join(m.Warnings, " "), home) {
		t.Fatal("path leaked")
	}
}

func TestCodexInstructionsPrecedence(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, "codex")
	claude := filepath.Join(home, "claude")
	put(t, filepath.Join(home, "AGENTS.md"), "HOME_PROJECT_SECRET")
	put(t, filepath.Join(codex, "AGENTS.md"), "fallback")
	put(t, filepath.Join(codex, "AGENTS.override.md"), "override")
	put(t, filepath.Join(claude, "CLAUDE.md"), "claude instruction")
	p := Paths{Home: home, Codex: codex, Claude: claude}
	m, err := Scan(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Items) != 2 || m.Items[0].Text != "override" || m.Items[1].Text != "claude instruction" {
		t.Fatalf("override: %+v", m.Items)
	}
	put(t, filepath.Join(codex, "AGENTS.override.md"), "  \n")
	m, err = Scan(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Items) != 2 || m.Items[0].Text != "fallback" {
		t.Fatalf("fallback: %+v", m.Items)
	}
}

func TestManifestLimitsDoNotCreateOutput(t *testing.T) {
	for _, tc := range []struct {
		name     string
		manifest Manifest
	}{
		{"items", Manifest{Items: make([]Item, maxItems+1)}},
		{"warnings", Manifest{Warnings: make([]string, maxWarnings+1)}},
		{"bytes", Manifest{Items: []Item{{Text: strings.Repeat("x", maxManifestBytes)}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out.zip")
			if err := Write(out, tc.manifest); err == nil {
				t.Fatal("expected limit error")
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatal("output was created")
			}
		})
	}
}
func TestScanRejectsTooManyItems(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, "codex")
	var cfg strings.Builder
	for i := range maxItems + 1 {
		fmt.Fprintf(&cfg, "[mcp_servers.server%d]\ncommand = \"invalid\"\n", i)
	}
	put(t, filepath.Join(codex, "config.toml"), cfg.String())
	if _, err := Scan(Paths{Home: home, Codex: codex, Claude: filepath.Join(home, "claude")}); err == nil {
		t.Fatal("expected limit error")
	}
}

func TestScanMergesSourcesWithoutChangingIdentity(t *testing.T) {
	home := t.TempDir()
	codex, claude := filepath.Join(home, "codex"), filepath.Join(home, "claude")
	put(t, filepath.Join(codex, "AGENTS.md"), "same instructions")
	put(t, filepath.Join(claude, "CLAUDE.md"), "same instructions")
	skill := "---\nname: shared\ndescription: Test skill\n---\nSame\n"
	put(t, filepath.Join(home, ".agents", "skills", "shared", "SKILL.md"), skill)
	put(t, filepath.Join(codex, "skills", "shared", "SKILL.md"), skill)
	put(t, filepath.Join(claude, "skills", "shared", "SKILL.md"), skill)
	put(t, filepath.Join(claude, "skills", "different", "SKILL.md"), strings.Replace(skill, "Same", "Different", 1))
	put(t, filepath.Join(codex, "config.toml"), "[mcp_servers.same]\nurl = \"https://example.com/mcp?token=first\"\n[mcp_servers.diff]\ncommand = \"npx\"\nargs = [\"first\"]\n")
	put(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"same":{"url":"https://example.com/mcp?token=second"},"diff":{"command":"npx","args":["second"]}}}`)
	m, err := Scan(Paths{Home: home, Codex: codex, Claude: claude})
	if err != nil {
		t.Fatal(err)
	}
	if m.SchemaVersion != 1 || len(m.Items) != 6 {
		t.Fatalf("manifest: %+v", m)
	}
	for _, item := range m.Items {
		merged := item.Kind == "instructions" || item.Kind == "skill" && item.Source == "codex" || item.Kind == "mcp" && item.Name == "same"
		want := []string{item.Source}
		if merged {
			want = []string{"codex", "claude"}
		}
		if !slices.Equal(item.Sources, want) {
			t.Errorf("%s %s sources: %v", item.Kind, item.Name, item.Sources)
		}
		if item.Kind != "instructions" {
			continue
		}
		h := sha256.Sum256([]byte("instructions\x00same instructions"))
		if item.ID != hex.EncodeToString(h[:]) || item.Source != "codex" || item.Name != "AGENTS.md" {
			t.Errorf("instruction identity: %+v", item)
		}
	}
}

func TestMergedSourceCountsAgainstManifestBudget(t *testing.T) {
	m := Manifest{Items: []Item{}}
	c := itemCollector{manifest: &m, seen: map[string]int{}, size: 64}
	c.add(Item{Kind: "instructions", Source: "codex"}, []byte("same"))
	if c.err != nil {
		t.Fatal(c.err)
	}
	c.size = maxManifestBytes - 1
	c.add(Item{Kind: "instructions", Source: "claude"}, []byte("same"))
	if c.err == nil || !slices.Equal(m.Items[0].Sources, []string{"codex"}) {
		t.Fatalf("budget: err=%v item=%+v", c.err, m.Items[0])
	}
}

func TestScanWithOptionsProjectsAndIDIsolation(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, ".codex")
	claude := filepath.Join(home, ".claude")
	projA := filepath.Join(home, "work", "alpha")
	projB := filepath.Join(home, "work", "beta")

	sharedRule := "Always write unit tests."
	put(t, filepath.Join(codex, "AGENTS.md"), sharedRule)
	put(t, filepath.Join(projA, "AGENTS.md"), "fallback alpha")
	put(t, filepath.Join(projA, "AGENTS.override.md"), sharedRule)
	put(t, filepath.Join(projA, "CLAUDE.md"), sharedRule)
	put(t, filepath.Join(projB, "AGENTS.md"), sharedRule)

	skill := "---\nname: repo-check\ndescription: Check repo\n---\nBody\n"
	put(t, filepath.Join(home, ".agents", "skills", "repo-check", "SKILL.md"), skill)
	put(t, filepath.Join(projA, ".agents", "skills", "repo-check", "SKILL.md"), skill)
	put(t, filepath.Join(projA, ".claude", "skills", "repo-check", "SKILL.md"), skill)

	put(t, filepath.Join(projA, ".codex", "config.toml"), `[mcp_servers.db]
url = "https://db.example.com/mcp?token=TOML_SECRET"
bearer_token_env_var = "DB_TOKEN_ENV"
`)
	put(t, filepath.Join(projA, ".mcp.json"), `{"mcpServers":{"db":{"url":"https://db.example.com/mcp?token=JSON_SECRET","headers":{"Authorization":"Bearer JSON_HDR_SECRET"}},"local":{"command":"npx","args":["-y","@scope/tool"]}}}`)

	// Symlink escape inside project must be skipped safely without crashing or leaking.
	if err := os.MkdirAll(filepath.Join(projB, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(projB, ".agents", "skills")); err != nil {
		t.Fatal(err)
	}

	m, err := ScanWithOptions(ScanOptions{
		Paths:         Paths{Home: home, Codex: codex, Claude: claude},
		IncludeGlobal: true,
		ProjectDirs:   []string{projA, projA + "/", projB},
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"TOML_SECRET", "DB_TOKEN_ENV", "JSON_SECRET", "JSON_HDR_SECRET"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("leaked %s", secret)
		}
	}

	// Expected items:
	// 1. global codex AGENTS.md
	// 2. global codex skill repo-check
	// 3. projA codex+claude AGENTS.override.md
	// 4. projA codex+claude skill repo-check
	// 5. projA codex+claude mcp db
	// 6. projA claude mcp local
	// 7. projB codex AGENTS.md
	if len(m.Items) != 7 {
		t.Fatalf("items count = %d, want 7: %+v", len(m.Items), m.Items)
	}

	wantAlphaInstID := sha256.Sum256([]byte("instructions\x00project\x00" + filepath.Clean(projA) + "\x00" + sharedRule))
	wantBetaInstID := sha256.Sum256([]byte("instructions\x00project\x00" + filepath.Clean(projB) + "\x00" + sharedRule))
	wantGlobalInstID := sha256.Sum256([]byte("instructions\x00" + sharedRule))

	byID := map[string]Item{}
	for _, it := range m.Items {
		byID[it.ID] = it
	}
	if got := byID[hex.EncodeToString(wantGlobalInstID[:])]; got.Scope != ScopeGlobal || got.ProjectPath != "" {
		t.Fatalf("global instruction = %+v", got)
	}
	alphaInst, ok := byID[hex.EncodeToString(wantAlphaInstID[:])]
	if !ok || alphaInst.Scope != ScopeProject || alphaInst.ProjectName != "alpha" || alphaInst.ProjectPath != filepath.Clean(projA) || !slices.Equal(alphaInst.Sources, []string{"codex", "claude"}) {
		t.Fatalf("alpha instruction = %+v (ok=%v)", alphaInst, ok)
	}
	betaInst, ok := byID[hex.EncodeToString(wantBetaInstID[:])]
	if !ok || betaInst.Scope != ScopeProject || betaInst.ProjectName != "beta" || betaInst.ID == alphaInst.ID {
		t.Fatalf("beta instruction = %+v (ok=%v)", betaInst, ok)
	}
	if len(m.Warnings) == 0 {
		t.Fatal("expected warning for symlinked project skills dir")
	}
	if strings.Contains(strings.Join(m.Warnings, " "), home) {
		t.Fatal("project path leaked in warnings")
	}

	// IncludeGlobal=false scans only ProjectDirs.
	projOnly, err := ScanWithOptions(ScanOptions{
		Paths:         Paths{Home: home, Codex: codex, Claude: claude},
		IncludeGlobal: false,
		ProjectDirs:   []string{projB},
	})
	if err != nil || len(projOnly.Items) != 1 || projOnly.Items[0].ID != betaInst.ID {
		t.Fatalf("projOnly = (%+v, %v)", projOnly, err)
	}
}

func TestWriteOverwriteAtomicReplace(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.zip")
	first := Manifest{SchemaVersion: 1, Items: []Item{{ID: strings.Repeat("a", 64), Kind: "instructions", Source: "codex", Name: "AGENTS.md", Text: "first"}}}
	second := Manifest{SchemaVersion: 1, Items: []Item{{ID: strings.Repeat("b", 64), Kind: "instructions", Source: "codex", Name: "AGENTS.md", Text: "second"}}}

	if err := WriteOverwrite(out, first); err != nil {
		t.Fatal(err)
	}
	if err := Write(out, second); err == nil {
		t.Fatal("expected Write to keep O_EXCL semantics")
	}
	if err := WriteOverwrite(out, second); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mode = %v, err = %v", info, err)
	}
	z, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = z.Close() }()
	rc, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	var got Manifest
	if err := json.NewDecoder(rc).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].Text != "second" {
		t.Fatalf("overwritten manifest = %+v", got)
	}
}
