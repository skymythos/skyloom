package chatbridge

import (
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/governance"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
)

// larkChatAllowlist keeps the interface value nil (not a typed nil wrapping a
// nil pointer) when no allowlist store exists, so the channel's fail-closed
// branch actually runs.
func LarkChatAllowlist(service *botgovernance.Service) conversation.ChatAllowlist {
	if service == nil {
		return nil
	}
	return service
}
