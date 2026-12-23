package application

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestLarkFlowRunLinkUsesCurrentConsoleAddress(t *testing.T) {
	t.Parallel()
	base := "https://old.example"
	var readErr error
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{ResolveConsoleBase: func(context.Context) (string, error) { return base, readErr }}}
	for _, address := range []string{"https://old.example", "https://new.example"} {
		base = address
		link, err := backend.flowRunLink(t.Context(), "workspace", "run")
		if err != nil || !strings.HasPrefix(link, address+"/") {
			t.Fatalf("link=%q err=%v", link, err)
		}
	}
	readErr = errors.New("database unavailable")
	if _, err := backend.flowRunLink(t.Context(), "workspace", "run"); !errors.Is(err, readErr) {
		t.Fatalf("error=%v", err)
	}
}
