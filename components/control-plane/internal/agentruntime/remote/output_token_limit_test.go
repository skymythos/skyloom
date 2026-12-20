package remote

import (
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func TestRemoteRejectsUnsupportedOutputTokenLimitBeforeCallingServer(t *testing.T) {
	client, err := NewClient(ClientConfig{Endpoint: "http://127.0.0.1:1", Token: strings.Repeat("x", 32)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close client: %v", err)
		}
	})
	for _, limit := range []int{-1, 128} {
		result, err := client.Run(t.Context(), agentruntime.RuntimeRequest{OutputTokenLimit: limit})
		if !errors.Is(err, ErrInvocation) || result.Presentation.FailureReason != "unsupported_output_token_limit" {
			t.Fatalf("limit=%d result=%+v err=%v", limit, result, err)
		}
	}
}
