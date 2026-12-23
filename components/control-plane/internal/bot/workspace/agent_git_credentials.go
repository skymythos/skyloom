package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (s *Service) resolveAgentGitCredentials(ctx context.Context, principal iam.Principal, access RuntimeAccess) ([]native.GitCredential, error) {
	// 群运行目录属于共享资料，个人 Git Token 不随模型凭据一起自动注入。
	if access.GroupID != "" {
		return nil, nil
	}
	if s.agentGitCredentials == nil {
		return nil, nil
	}
	credentials, err := s.agentGitCredentials(ctx, principal)
	if err != nil {
		return nil, ErrUnavailable
	}
	return credentials, nil
}

// The legacy HTTP stream is also a persistence boundary: its caller no longer
// possesses the credentials resolved here, so redact before emitting any event.
func redactAgentGitEvent(event native.Event, credentials []native.GitCredential) (native.Event, error) {
	if len(credentials) == 0 {
		return event, nil
	}
	data, err := json.Marshal(event)
	if err != nil {
		return native.Event{}, ErrInvalid
	}
	for _, credential := range credentials {
		for _, value := range credential.RedactionValues() {
			if value == "" {
				continue
			}
			encoded, _ := json.Marshal(value)
			data = bytes.ReplaceAll(data, encoded[1:len(encoded)-1], []byte("[REDACTED]"))
		}
	}
	if json.Unmarshal(data, &event) != nil {
		return native.Event{}, ErrInvalid
	}
	return event, nil
}
