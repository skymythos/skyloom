package sandboxaccessv1semantic

import (
	"bytes"
	"errors"
	"testing"
	"time"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"google.golang.org/protobuf/proto"
)

func TestSealerRoundTripPathsTamperAndExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	sealer, err := NewSealer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealer.now = func() time.Time { return now }
	grant := &sandboxaccessv1.SandboxAccessGrant{GrantId: "grant-1", SubjectId: "user-1", WorkspaceId: "workspace-1", TaskId: "task-1", RuntimeGeneration: 2, IssuedAtUnixMillis: now.UnixMilli(), ExpiresAtUnixMillis: now.Add(5 * time.Minute).UnixMilli(), AllowedApps: []sandboxaccessv1.SandboxApp{sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT}}
	token, err := sealer.Seal(grant)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := sealer.Open(token)
	if err != nil || opened.GetTaskId() != grant.GetTaskId() || TaskPath(opened) != "/sandboxes/workspace-1/task-1/" || AppPath(opened, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT) != "/sandboxes/workspace-1/task-1/agent/" {
		t.Fatalf("opened=%v err=%v", opened, err)
	}
	if app, ok := AppFromPath(opened, "/sandboxes/workspace-1/task-1/agent/"); !ok || app != sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT {
		t.Fatalf("app=%v ok=%t", app, ok)
	}
	if _, ok := AppFromPath(opened, "/sandboxes/workspace-1/task-1/terminal/ws"); ok {
		t.Fatal("single-application grant crossed into Terminal")
	}
	if _, ok := AppFromPath(opened, "/sandboxes/workspace-1/task-1/agent/../terminal/"); ok {
		t.Fatal("path traversal must not select a Sandbox application")
	}
	if _, err = sealer.Open(token + "x"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("tamper error=%v", err)
	}
	sealer.now = func() time.Time { return now.Add(6 * time.Minute) }
	if _, err = sealer.Open(token); !errors.Is(err, ErrExpiredToken) {
		t.Fatalf("expiry error=%v", err)
	}
}

func TestSealerRejectsMissingDuplicateAndUnknownApps(t *testing.T) {
	now := time.Now().UTC()
	sealer, _ := NewSealer(bytes.Repeat([]byte{3}, 32))
	sealer.now = func() time.Time { return now }
	base := &sandboxaccessv1.SandboxAccessGrant{GrantId: "grant-1", SubjectId: "user-1", WorkspaceId: "workspace-1", TaskId: "task-1", RuntimeGeneration: 1, IssuedAtUnixMillis: now.UnixMilli(), ExpiresAtUnixMillis: now.Add(time.Minute).UnixMilli()}
	for _, apps := range [][]sandboxaccessv1.SandboxApp{nil, {sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT}, {sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL}, {sandboxaccessv1.SandboxApp_SANDBOX_APP_UNSPECIFIED}} {
		grant := proto.Clone(base).(*sandboxaccessv1.SandboxAccessGrant)
		grant.AllowedApps = apps
		if _, err := sealer.Seal(grant); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("apps=%v error=%v", apps, err)
		}
	}
}

func TestAgentTargetAcceptsOnlyCanonicalAttemptRoute(t *testing.T) {
	target := AgentTarget(7, "frontend", 2)
	if target != "g/7/worknodes/frontend/attempts/2/" || !ValidAppTarget(sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, target) {
		t.Fatalf("target = %q", target)
	}
	for _, invalid := range []string{"g/0/worknodes/frontend/attempts/2/", "g/7/worknodes/../attempts/2/", "g/7/worknodes/frontend/attempts/2", "/g/7/worknodes/frontend/attempts/2/"} {
		if ValidAppTarget(sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, invalid) {
			t.Fatalf("accepted invalid target %q", invalid)
		}
	}
	if ValidAppTarget(sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL, target) {
		t.Fatal("terminal accepted an Agent attempt target")
	}
	if !ValidAppTarget(sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL, target) {
		t.Fatal("session terminal rejected an Attempt target")
	}
	if ValidAppTarget(sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL, "") {
		t.Fatal("session terminal accepted an empty Attempt target")
	}
}
