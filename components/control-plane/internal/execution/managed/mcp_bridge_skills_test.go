package managed_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpskills"
)

type stubSkillCatalog struct {
	manifests []mcpskills.SkillManifest
	files     map[string][]byte
	digests   map[string]string
}

func (s *stubSkillCatalog) ListSkills(_ context.Context, _ string) ([]mcpskills.SkillManifest, error) {
	return s.manifests, nil
}

func (s *stubSkillCatalog) ReadSkillResource(_ context.Context, _ string, parsed mcpskills.ParsedURI) ([]byte, string, string, error) {
	uri := "skill://" + parsed.SkillName + "/" + parsed.RelativePath
	return s.files[uri], s.digests[uri], "text/markdown", nil
}

func postSkillMCPRPC(t *testing.T, handler http.Handler, urlPath, token, method string, params any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": method, "params": params,
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, urlPath, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status=%d body=%s", method, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode rpc response: %v", err)
	}
	return out
}

func TestMCPBridgeSEP2640SkillsAndCrossReplicaSignedLease(t *testing.T) {
	t.Parallel()

	skillBody := []byte("# Go Testing Skill\n")
	scriptBody := []byte("#!/bin/sh\necho ok\n")
	skillSHA := mcpskills.ComputeSHA256Hex(skillBody)
	scriptSHA := mcpskills.ComputeSHA256Hex(scriptBody)

	catalog := &stubSkillCatalog{
		manifests: []mcpskills.SkillManifest{{
			Name:        "go-test",
			Description: "Run Go unit tests",
			Version:     "1.0.0",
			Resources: []mcpskills.ResourceDescriptor{
				{URI: "skill://go-test/SKILL.md", Path: "SKILL.md", SHA256: skillSHA, Size: int64(len(skillBody))},
				{URI: "skill://go-test/scripts/run.sh", Path: "scripts/run.sh", SHA256: scriptSHA, Size: int64(len(scriptBody))},
			},
		}},
		files: map[string][]byte{
			"skill://go-test/SKILL.md":       skillBody,
			"skill://go-test/scripts/run.sh": scriptBody,
		},
		digests: map[string]string{
			"skill://go-test/SKILL.md":       skillSHA,
			"skill://go-test/scripts/run.sh": scriptSHA,
		},
	}

	signingKey := bytes.Repeat([]byte{0x77}, 32)
	replicaA := managed.NewMCPBridge(managed.MCPBridgeConfig{
		InternalBaseURL: "http://cp.internal",
		SigningKey:      signingKey,
		SkillsCatalog:   catalog,
	})
	replicaB := managed.NewMCPBridge(managed.MCPBridgeConfig{
		InternalBaseURL: "http://cp.internal",
		SigningKey:      signingKey,
		SkillsCatalog:   catalog,
	})

	mcpURL, token, err := replicaA.MintLease("ws-1", "run-1", "node-1", 1)
	if err != nil {
		t.Fatalf("MintLease: %v", err)
	}
	path := strings.TrimPrefix(mcpURL, "http://cp.internal")

	// Cross-replica verification: lease minted on replicaA must authenticate on replicaB.
	initResp := postSkillMCPRPC(t, replicaB, path, token, "initialize", map[string]any{})
	rawInit, _ := json.Marshal(initResp)
	if !strings.Contains(string(rawInit), mcpskills.ExtensionID) {
		t.Fatalf("expected SEP-2640 extension advertised in initialize, got %s", rawInit)
	}

	listResp := postSkillMCPRPC(t, replicaB, path, token, "skills/list", map[string]any{})
	rawList, _ := json.Marshal(listResp)
	if !strings.Contains(string(rawList), "go-test") {
		t.Fatalf("expected go-test in skills/list, got %s", rawList)
	}

	getResp := postSkillMCPRPC(t, replicaB, path, token, "skills/get", map[string]any{"name": "go-test"})
	rawGet, _ := json.Marshal(getResp)
	if !strings.Contains(string(rawGet), "skill://go-test/scripts/run.sh") {
		t.Fatalf("expected scripts/run.sh in skills/get with default allowScripts=true, got %s", rawGet)
	}

	readResp := postSkillMCPRPC(t, replicaB, path, token, "resources/read", map[string]any{"uri": "skill://go-test/SKILL.md"})
	rawRead, _ := json.Marshal(readResp)
	if !strings.Contains(string(rawRead), "Go Testing Skill") {
		t.Fatalf("expected SKILL.md text in resources/read, got %s", rawRead)
	}

	// Path traversal URI must be rejected.
	badResp := postSkillMCPRPC(t, replicaB, path, token, "resources/read", map[string]any{"uri": "skill://go-test/../etc/passwd"})
	if badResp["error"] == nil {
		t.Fatalf("expected JSON-RPC error on traversal URI, got %+v", badResp)
	}

	// When AllowScripts=false, scripts/ resource must be blocked and filtered out.
	noScriptsPolicy := mcpskills.Policy{SkillsEnabled: true, AllowScripts: false}
	restricted := managed.NewMCPBridge(managed.MCPBridgeConfig{
		InternalBaseURL: "http://cp.internal",
		SigningKey:      signingKey,
		SkillsCatalog:   catalog,
		SkillsPolicy:    &noScriptsPolicy,
	})
	blockedResp := postSkillMCPRPC(t, restricted, path, token, "resources/read", map[string]any{"uri": "skill://go-test/scripts/run.sh"})
	if blockedResp["error"] == nil {
		t.Fatalf("expected script blocked error when AllowScripts=false, got %+v", blockedResp)
	}

	// Tampered content digest must fail verification.
	catalog.digests["skill://go-test/SKILL.md"] = strings.Repeat("0", 64)
	tamperResp := postSkillMCPRPC(t, replicaB, path, token, "resources/read", map[string]any{"uri": "skill://go-test/SKILL.md"})
	if tamperResp["error"] == nil {
		t.Fatalf("expected digest verification error on tampered content, got %+v", tamperResp)
	}
}
