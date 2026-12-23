package capabilityprovisioner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPrepareResolvedMergesSkillsAndKeepsMCPHeadersTransient(t *testing.T) {
	p, _ := newProvisioner(t, standardDefinitions())
	oldDigest, newDigest := strings.Repeat("a", 64), strings.Repeat("b", 64)
	previous := Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, Skills: []sandbox.SkillBundleLock{{ID: "old", SkillName: "old", Version: "1.0.0", Digest: "sha256:" + oldDigest, BlobRef: oldDigest, DownloadURL: p.downloadURL(oldDigest), EntryPoint: "SKILL.md"}}, StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "managed-role", Skills: []string{"old"}}}}}
	assets := []ResolvedAsset{{Kind: "skill", ID: "skill-id", Name: "new", Version: "1.0.0", Digest: newDigest, Required: true}, {Kind: "mcp", ID: "mcp-id", Name: "issues", Version: "1.0.0", Digest: newDigest, URL: "https://mcp.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer private-value"}, Required: true}}
	result, err := p.PrepareResolved("task-assets", "managed-role", previous, assets)
	if err != nil {
		t.Fatal(err)
	}
	token, err := p.verifyDownloadToken(result.DownloadToken)
	if err != nil || len(token.Digests) != 2 || !slices.Contains(token.Digests, oldDigest) || !slices.Contains(token.Digests, newDigest) {
		t.Fatalf("download grant = %#v, %v", token, err)
	}
	encoded, _ := json.Marshal(result.Lock)
	if strings.Contains(string(encoded), "private-value") {
		t.Fatal("plaintext header persisted in capability lock")
	}
	remote := result.Lock.RemoteMCP[0]
	if string(result.MCPSecrets[remote.ID][remote.CredentialHeaders["Authorization"]]) != "Bearer private-value" {
		t.Fatal("MCP credential was not delivered as transient secret")
	}
	if len(result.Lock.StageProfiles) != 1 || len(result.Lock.StageProfiles[0].Skills) != 2 || len(result.Lock.StageProfiles[0].MCP) != 1 {
		t.Fatalf("profile %#v", result.Lock.StageProfiles)
	}
}

func TestPrepareResolvedRejectsRuntimeCollisionsAndUnsafeAssets(t *testing.T) {
	p, _ := newProvisioner(t, standardDefinitions())
	skill := ResolvedAsset{Kind: "skill", ID: "one", Name: "shared", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	duplicate := skill
	duplicate.ID = "two"
	cases := [][]ResolvedAsset{{skill, duplicate}, {{Kind: "skill", ID: "bad", Name: "bad", Version: "1.0.0", Digest: "invalid"}}, {{Kind: "unknown", Digest: skill.Digest}}, {{Kind: "mcp", ID: "one", Name: "x", Version: "1.0.0", Digest: skill.Digest, URL: "http://127.0.0.1/mcp"}}, {{Kind: "mcp", ID: "one", Name: "x", Version: "1.0.0", Digest: skill.Digest, URL: "https://mcp.example.com/mcp", Headers: map[string]string{"Authorization": "bad\nvalue"}}}}
	for _, assets := range cases {
		if _, err := p.PrepareResolved("task", "managed-role", Result{}, assets); err == nil {
			t.Fatalf("accepted %#v", assets)
		}
	}
	if _, err := p.PrepareResolved("", "managed-role", Result{}, nil); err == nil {
		t.Fatal("empty task accepted")
	}
}
