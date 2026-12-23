package planningasset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type failedGetDiscovery struct {
	sessionDiscovery
	err error
}

func (d failedGetDiscovery) Get(context.Context, identity.Principal, GetRequest) (Detail, error) {
	return Detail{}, d.err
}

func TestRuntimeSessionClassifiesAssetFailuresWithoutLeakingCause(t *testing.T) {
	for _, tt := range []struct {
		cause  error
		reason string
	}{
		{ErrNotFound, "asset_not_found"}, {ErrDigestChanged, "asset_digest_changed"}, {ErrForbidden, "asset_access_denied"}, {ErrInvalidRequest, "invalid_asset_reference"}, {errors.New("private-database-error"), "asset_read_failed"},
	} {
		t.Run(tt.reason, func(t *testing.T) {
			factory, err := NewRuntimeSessionFactory(failedGetDiscovery{err: fmt.Errorf("private-credential: %w", tt.cause)})
			if err != nil {
				t.Fatal(err)
			}
			session, err := factory.NewPlanningToolSession(t.Context(), member("engineering"), "engineering")
			if err != nil {
				t.Fatal(err)
			}
			_, err = session.ExecuteRuntimeTool(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: "engineering", Name: "worknode_get__v1", Arguments: json.RawMessage(`{"workspaceId":"engineering","name":"review","version":"1.2.3","digest":"` + digest("a") + `"}`)})
			var classified interface{ PlanningFailureReason() string }
			if !errors.Is(err, tt.cause) || !errors.As(err, &classified) || classified.PlanningFailureReason() != tt.reason {
				t.Fatalf("lost asset error classification: %v", err)
			}
			if strings.Contains(err.Error(), "private-") {
				t.Fatal("raw dependency error leaked")
			}
		})
	}
}
