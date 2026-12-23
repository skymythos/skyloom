package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestPlaintextAgentBotDefaultsToLoopback(t *testing.T) {
	loopbackAddress, _ := net.ResolveTCPAddr("tcp", "127.0.0.1:8090")
	if _, err := transportOptions(loopbackAddress, false, "", ""); err != nil {
		t.Fatal(err)
	}
	publicAddress, _ := net.ResolveTCPAddr("tcp", "0.0.0.0:8090")
	if _, err := transportOptions(publicAddress, false, "", ""); err == nil {
		t.Fatal("non-loopback plaintext address was accepted")
	}
	if _, err := transportOptions(publicAddress, true, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestLoadTokenRequiresProtectedFileContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("0123456789abcdef0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	token, err := loadToken(path)
	if err != nil || token != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("loadToken() = %q, %v", token, err)
	}
}

func TestLoadTokenRejectsWorldReadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("0123456789abcdef0123456789abcdef\n"), 0o604); err != nil {
		t.Fatal(err)
	}
	if _, err := loadToken(path); err == nil {
		t.Fatal("world-readable Agent Bot token was accepted")
	}
}
