package mcpstdio

import (
	runner "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"strings"
	"testing"
)

func TestRuntimeMatchesFrozenCommandAndEnvironmentKeys(t *testing.T) {
	lock := runner.StdioMCPLock{Command: "node", Args: []string{"server.js"}, EnvKeys: []string{"TOKEN"}}
	server := Server{Command: "node", Args: []string{"server.js"}, Env: map[string]string{"TOKEN": "personal"}}
	if err := Match(server, lock); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Server){func(s *Server) { s.Command = "other" }, func(s *Server) { s.Args = []string{"other.js"} }, func(s *Server) { s.Env = map[string]string{"EXTRA": "secret"} }, func(s *Server) { s.Env = map[string]string{"TOKEN": "bad\n"} }, func(s *Server) { s.Env = map[string]string{"TOKEN": strings.Repeat("x", 8193)} }} {
		copy := server
		change(&copy)
		if Match(copy, lock) == nil {
			t.Fatal("modified runtime accepted")
		}
	}
	if Validate(Server{Command: "node --eval"}) == nil {
		t.Fatal("inline argv accepted")
	}
}
