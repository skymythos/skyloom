package chatbridge

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestConfigureComposerPredictionsUsesEmbeddedRuntime(t *testing.T) {
	t.Parallel()
	application := &workspaceagent.Application{}
	if err := ConfigureComposerPredictions(application); err != nil {
		t.Fatal(err)
	}
	_, err := application.PredictComposer(context.Background(), identity.Principal{}, workspaceagent.ComposerPredictionRequest{})
	if !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("prediction service was not configured: %v", err)
	}
	if err = ConfigureComposerPredictions(nil); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("nil application = %v", err)
	}
}
