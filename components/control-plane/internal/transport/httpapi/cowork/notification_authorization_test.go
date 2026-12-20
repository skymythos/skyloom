package agentshttp

import (
	"fmt"
	"strings"
	"testing"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
)

func TestMissingNotificationOAuthGrantHasActionableAdmissionError(t *testing.T) {
	status, code, info := coworkFault(fmt.Errorf("%w: %w", agents.ErrForbidden, notificationconnection.ErrAuthorization))
	if status != 422 || code != "cowork.notification_authorization_required" || !strings.Contains(info, "连接与授权") {
		t.Fatal(status, code, info)
	}
}
