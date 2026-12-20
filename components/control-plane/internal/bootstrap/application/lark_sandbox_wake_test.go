package application

import (
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

func TestLarkPlatformBackendWakesStoppedAndBlocksRecoveryEnvironment(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	now := time.Now().UTC()
	selectedMachine := "not-called"
	application := newTestWorkspaceApplication(t, &selectedMachine)
	stoppedEnv := developmentenvironment.Environment{
		ID:           "env-stopped",
		OwnerID:      principal.SubjectID,
		Name:         "我的个人沙箱",
		Status:       developmentenvironment.StatusStopped,
		DesiredState: developmentenvironment.DesiredStopped,
		Ready:        false,
	}
	deletedEnv := developmentenvironment.Environment{
		ID:        "env-deleted",
		OwnerID:   principal.SubjectID,
		Status:    developmentenvironment.StatusDeleted,
		DeletedAt: &now,
		Ready:     false,
	}
	recoveryEnv := developmentenvironment.Environment{
		ID:      "env-recovery",
		OwnerID: principal.SubjectID,
		Status:  developmentenvironment.StatusRecoveryFailed,
		Ready:   false,
	}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity:       identity,
		WorkspaceAgent: application,
		Assistant:      stubLarkPlatformAssistant{},
		Development:    stubDevelopmentEnvironments{values: []developmentenvironment.Environment{stoppedEnv, deletedEnv, recoveryEnv}},
		Now:            func() time.Time { return now },
	}}

	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}
	selected, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "dev-machine", Args: []string{stoppedEnv.ID}})
	if err != nil || selected.Session.EnvironmentID != stoppedEnv.ID {
		t.Fatalf("expected stopped env to be selectable, got %#v err=%v", selected, err)
	}
	submitted, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, selected.Session, botchannel.Input{Text: "唤醒沙箱并检查", IdempotencyKey: "msg-wake-1"})
	if err != nil || submitted.Execution == nil || !strings.Contains(submitted.Text, "唤醒") {
		t.Fatalf("expected wake submission on stopped env, got %#v err=%v", submitted, err)
	}

	for _, blockedID := range []string{deletedEnv.ID, recoveryEnv.ID} {
		res, selErr := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "dev-machine", Args: []string{blockedID}})
		if selErr != nil || res.Session.EnvironmentID != "" || !strings.Contains(res.Text, "未找到本人可用") {
			t.Fatalf("expected %s to be blocked, got %#v err=%v", blockedID, res, selErr)
		}
	}
}

func TestSnapshotFromDevelopmentEnvDistinguishesStoppedAndWaking(t *testing.T) {
	t.Parallel()
	checked := time.Now().UTC()
	cases := []struct {
		name         string
		env          developmentenvironment.Environment
		wantStopped  bool
		wantWaking   bool
		wantColdWake bool
		wantReady    bool
	}{
		{
			name:         "stopped",
			env:          developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredStopped, Status: developmentenvironment.StatusStopped},
			wantStopped:  true,
			wantColdWake: true,
		},
		{
			name:         "stopping",
			env:          developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredStopped, Status: developmentenvironment.StatusStopping},
			wantStopped:  true,
			wantColdWake: true,
		},
		{
			name:        "upgrading",
			env:         developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredStopped, Status: developmentenvironment.StatusUpgrading},
			wantStopped: true,
		},
		{
			name:        "resizing",
			env:         developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredStopped, Status: developmentenvironment.StatusResizing},
			wantStopped: true,
		},
		{
			name:         "starting",
			env:          developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredRunning, Status: developmentenvironment.StatusStarting},
			wantWaking:   true,
			wantColdWake: true,
		},
		{
			name: "ready-checking-initial",
			env: developmentenvironment.Environment{
				DesiredState: developmentenvironment.DesiredRunning,
				Status:       "running",
				Ready:        true,
				ManagedServices: []developmentenvironment.ManagedService{{
					ID:     "workspace-api",
					Health: developmentenvironment.ManagedServiceHealth{State: "checking"},
				}},
			},
			wantWaking:   true,
			wantColdWake: true,
			wantReady:    true,
		},
		{
			name: "ready-healthy",
			env: developmentenvironment.Environment{
				DesiredState: developmentenvironment.DesiredRunning,
				Status:       "running",
				Ready:        true,
				ManagedServices: []developmentenvironment.ManagedService{{
					ID:     "workspace-api",
					Health: developmentenvironment.ManagedServiceHealth{State: developmentenvironment.ManagedServiceHealthHealthy, CheckedAt: &checked},
				}},
			},
			wantReady: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := chatbridge.SnapshotFromDevelopmentEnv(tc.env)
			if snap.Stopped != tc.wantStopped || snap.Waking != tc.wantWaking || snap.ColdOrWaking != tc.wantColdWake || snap.Ready != tc.wantReady {
				t.Fatalf("snapshot=%+v, want stopped=%v waking=%v coldOrWaking=%v ready=%v", snap, tc.wantStopped, tc.wantWaking, tc.wantColdWake, tc.wantReady)
			}
		})
	}
}
