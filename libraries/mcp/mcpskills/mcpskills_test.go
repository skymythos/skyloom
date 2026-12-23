package mcpskills_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
)

func TestAdvertiseExtensionMatchesTransportAndPolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		transport mcpskills.Transport
		policy    mcpskills.Policy
		want      bool
	}{
		{name: "streamable HTTP enabled", transport: mcpskills.TransportStreamableHTTP, policy: mcpskills.DefaultPolicy(), want: true},
		{name: "streamable HTTP disabled", transport: mcpskills.TransportStreamableHTTP, policy: mcpskills.Policy{SkillsEnabled: false, AllowScripts: true}, want: false},
		{name: "legacy SSE never advertises even when enabled", transport: mcpskills.TransportLegacySSE, policy: mcpskills.DefaultPolicy(), want: false},
		{name: "unknown transport never advertises", transport: mcpskills.Transport("unknown"), policy: mcpskills.DefaultPolicy(), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := mcpskills.AdvertiseExtension(tc.transport, tc.policy); got != tc.want {
				t.Fatalf("AdvertiseExtension(%q, %+v) = %v, want %v", tc.transport, tc.policy, got, tc.want)
			}
		})
	}
}

func TestParseAndAuthorizeSkillURI(t *testing.T) {
	t.Parallel()
	parsed, err := mcpskills.ParseSkillURI("skill://deploy-helper/SKILL.md")
	if err != nil || parsed.SkillName != "deploy-helper" || parsed.RelativePath != "SKILL.md" {
		t.Fatalf("ParseSkillURI valid = %+v err=%v", parsed, err)
	}

	for _, bad := range []string{
		"file:///etc/passwd",
		"https://example.com/SKILL.md",
		"skill://only-name",
		"skill://demo/../secret.txt",
		"skill://demo/./SKILL.md",
		"skill://demo//SKILL.md",
		"skill://demo/SKILL.md?x=1",
		"skill://demo/SKILL.md#frag",
		"skill://demo/scripts\\run.sh",
		"skill://demo/ spaced/SKILL.md",
	} {
		if _, err := mcpskills.ParseSkillURI(bad); !errors.Is(err, mcpskills.ErrInvalidSkillURI) {
			t.Fatalf("ParseSkillURI(%q) err=%v, want ErrInvalidSkillURI", bad, err)
		}
	}

	if _, err := mcpskills.AuthorizeResource(mcpskills.Policy{SkillsEnabled: false, AllowScripts: true}, "skill://demo/SKILL.md"); !errors.Is(err, mcpskills.ErrSkillsDisabled) {
		t.Fatalf("disabled policy err=%v, want ErrSkillsDisabled", err)
	}
	if _, err := mcpskills.AuthorizeResource(mcpskills.Policy{SkillsEnabled: true, AllowScripts: true}, "skill://demo/scripts/check.sh"); err != nil {
		t.Fatalf("allowScripts=true should allow scripts/, got err=%v", err)
	}
	if _, err := mcpskills.AuthorizeResource(mcpskills.Policy{SkillsEnabled: true, AllowScripts: false}, "skill://demo/scripts/check.sh"); !errors.Is(err, mcpskills.ErrScriptBlocked) {
		t.Fatalf("allowScripts=false err=%v, want ErrScriptBlocked", err)
	}
}

func TestVerifyContentDigestAndManifest(t *testing.T) {
	t.Parallel()
	body := []byte("# Skill instructions\n")
	digest := mcpskills.ComputeSHA256Hex(body)
	if err := mcpskills.VerifyContentDigest(digest, body); err != nil {
		t.Fatalf("VerifyContentDigest exact: %v", err)
	}
	if err := mcpskills.VerifyContentDigest("sha256:"+digest, body); err != nil {
		t.Fatalf("VerifyContentDigest prefixed: %v", err)
	}
	if err := mcpskills.VerifyContentDigest(digest, []byte("tampered")); !errors.Is(err, mcpskills.ErrDigestMismatch) {
		t.Fatalf("tampered err=%v, want ErrDigestMismatch", err)
	}
	if err := mcpskills.VerifyContentDigest("not-hex", body); !errors.Is(err, mcpskills.ErrDigestMismatch) {
		t.Fatalf("bad digest err=%v, want ErrDigestMismatch", err)
	}
	oversized := bytes.Repeat([]byte("a"), mcpskills.MaxResourceBytes+1)
	if err := mcpskills.VerifyContentDigest(mcpskills.ComputeSHA256Hex(oversized), oversized); !errors.Is(err, mcpskills.ErrResourceTooLarge) {
		t.Fatalf("oversized err=%v, want ErrResourceTooLarge", err)
	}

	valid := mcpskills.SkillManifest{
		Name: "deploy-helper",
		Resources: []mcpskills.ResourceDescriptor{
			{URI: "skill://deploy-helper/SKILL.md", Path: "SKILL.md", SHA256: digest, Size: int64(len(body))},
		},
	}
	if err := mcpskills.ValidateManifest(valid); err != nil {
		t.Fatalf("ValidateManifest valid: %v", err)
	}
	wrongOwner := valid
	wrongOwner.Resources = []mcpskills.ResourceDescriptor{
		{URI: "skill://other/SKILL.md", Path: "SKILL.md", SHA256: digest},
	}
	if err := mcpskills.ValidateManifest(wrongOwner); !errors.Is(err, mcpskills.ErrInvalidManifest) {
		t.Fatalf("wrongOwner err=%v, want ErrInvalidManifest", err)
	}
}
