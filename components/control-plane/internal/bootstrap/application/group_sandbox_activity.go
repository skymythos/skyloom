package application

import (
	"context"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type groupSandboxActivity struct {
	provider       sandbox.Provider
	load           func(context.Context, string) (group.Record, error)
	client         *http.Client
	port           int32
	daemonTokenKey []byte
}

func (a groupSandboxActivity) ActiveExecutions(ctx context.Context, groupID, environmentID string) (bool, error) {
	return group.NewHTTPActivity(group.HTTPActivityConfig{
		Provider: a.provider, Load: a.load, Client: a.client, Port: a.port, DaemonTokenKey: a.daemonTokenKey,
	}).ActiveExecutions(ctx, groupID, environmentID)
}

var decodeGroupSandboxActivity = group.DecodeActivityResponse
var _ group.Activity = groupSandboxActivity{}
