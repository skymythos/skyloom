package runnerv1

import (
	"strings"
	"testing"
)

func stdioLockFixture() CapabilityLock {
	return CapabilityLock{Version: CapabilityLockVersion, StdioMCP: []StdioMCPLock{{ID: "asset", ServerName: "tools", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64), Command: "npx", Args: []string{"--yes", "example"}, EnvKeys: []string{"TOKEN"}, Required: true}}, StageProfiles: []StageCapabilityProfile{{WorkNodeID: "work", MCP: []string{"asset"}}}}
}
func TestStdioMCPRequiresFrozenIdentityAndStageAuthorization(t *testing.T) {
	if err := ValidateCapabilityLock(stdioLockFixture()); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*CapabilityLock){
		"digest":         func(l *CapabilityLock) { l.StdioMCP[0].Digest = "latest" },
		"version":        func(l *CapabilityLock) { l.StdioMCP[0].Version = "latest" },
		"name":           func(l *CapabilityLock) { l.StdioMCP[0].ServerName = "../tools" },
		"inline argv":    func(l *CapabilityLock) { l.StdioMCP[0].Command = "npx example" },
		"duplicate key":  func(l *CapabilityLock) { l.StdioMCP[0].EnvKeys = []string{"TOKEN", "TOKEN"} },
		"unknown key":    func(l *CapabilityLock) { l.StdioMCP[0].EnvKeys = []string{"bad-key"} },
		"unassigned":     func(l *CapabilityLock) { l.StageProfiles[0].MCP = nil },
		"unknown":        func(l *CapabilityLock) { l.StageProfiles[0].MCP = []string{"other"} },
		"duplicate":      func(l *CapabilityLock) { l.StdioMCP = append(l.StdioMCP, l.StdioMCP[0]) },
		"duplicate name": func(l *CapabilityLock) { s := l.StdioMCP[0]; s.ID = "second"; l.StdioMCP = append(l.StdioMCP, s) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			lock := stdioLockFixture()
			change(&lock)
			if ValidateCapabilityLock(lock) == nil {
				t.Fatal("invalid lock accepted")
			}
		})
	}
	if (CapabilityLock{StdioMCP: stdioLockFixture().StdioMCP}).Empty() {
		t.Fatal("stdio-only lock treated as empty")
	}
}
