package chatbridge

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

func TestInboxUnavailableReasonFromEnv(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		env  developmentenvironment.Environment
		want string
	}{
		{
			name: "stopped",
			env:  developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredStopped, Status: developmentenvironment.StatusStopped},
			want: workspaceagent.InboxReasonSandboxStopped,
		},
		{
			name: "starting",
			env:  developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredRunning, Status: developmentenvironment.StatusStarting},
			want: workspaceagent.InboxReasonSandboxStarting,
		},
		{
			name: "ready_service_checking",
			env: developmentenvironment.Environment{
				DesiredState: developmentenvironment.DesiredRunning,
				Status:       "running",
				Ready:        true,
				ManagedServices: []developmentenvironment.ManagedService{{
					ID:     "workspace-api",
					Health: developmentenvironment.ManagedServiceHealth{State: developmentenvironment.ManagedServiceHealthChecking},
				}},
			},
			want: workspaceagent.InboxReasonSandboxStarting,
		},
		{
			name: "upgrading",
			env:  developmentenvironment.Environment{DesiredState: developmentenvironment.DesiredRunning, Status: developmentenvironment.StatusUpgrading},
			want: workspaceagent.InboxReasonSandboxStarting,
		},
		{
			name: "unhealthy",
			env: developmentenvironment.Environment{
				DesiredState: developmentenvironment.DesiredRunning,
				Status:       "running",
				Ready:        true,
				ManagedServices: []developmentenvironment.ManagedService{{
					ID:     "workspace-api",
					Health: developmentenvironment.ManagedServiceHealth{State: developmentenvironment.ManagedServiceHealthUnhealthy},
				}},
			},
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := inboxUnavailableReasonFromEnv(tc.env); got != tc.want {
				t.Fatalf("inboxUnavailableReasonFromEnv() = %q, want %q", got, tc.want)
			}
		})
	}
}
