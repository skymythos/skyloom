package platformconfighttp

import (
	"context"
	"net/http"
	"testing"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
)

type policyQuery struct{ ModelPolicies }

func (policyQuery) ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error) {
	return nil, modelpolicy.ErrConflict
}

type connectorQuery struct{ ConnectorDefinitions }

func (connectorQuery) ListConnectorDefinitions(context.Context, iam.Principal, string) ([]connectordefinition.ConnectorDefinition, error) {
	return nil, connectordefinition.ErrNotFound
}

type notificationQuery struct{ UserState }

func (notificationQuery) ListNotifications(context.Context, iam.Principal, string) ([]userstate.Notification, error) {
	return nil, userstate.ErrForbidden
}

// 只装配当前领域，也应到达该领域的错误映射；不得依赖一个重新组合的万能Experience服务。
func TestGovernancePortsAreIndependentAndPreserveWireErrors(t *testing.T) {
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}}
	for _, test := range []struct {
		name, path string
		config     Config
		status     int
		code       string
	}{
		{"model", "/api/v1/governance/model-policy-list?workspaceId=workspace-a", Config{ModelPolicies: policyQuery{}}, http.StatusConflict, "workspace_governance.revision_conflict"},
		{"connector", "/api/v1/governance/connector-list?workspaceId=workspace-a", Config{ConnectorDefinitions: connectorQuery{}}, http.StatusNotFound, "workspace_governance.not_found"},
		{"notification", "/api/v1/notification/list?workspaceId=workspace-a", Config{UserState: notificationQuery{}}, http.StatusForbidden, "auth.forbidden"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertEnvelope(t, serve(New(test.config), http.MethodGet, test.path, "", member, ""), test.status, test.code)
		})
	}
}
