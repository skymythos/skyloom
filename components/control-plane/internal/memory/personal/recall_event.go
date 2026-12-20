package personalmemory

import (
	"context"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"strings"
)

// GetRecallEvent 按当前用户与精确 ID 读取不可变召回；不存在不补造当前记忆。
func (s *service) GetRecallEvent(ctx context.Context, p identity.Principal, id string) (RecallEvent, error) {
	user, err := requireUser(p)
	if err != nil {
		return RecallEvent{}, err
	}
	if strings.TrimSpace(id) == "" {
		return RecallEvent{}, ErrInvalid
	}
	return s.repository.GetRecallEvent(ctx, user, id)
}
