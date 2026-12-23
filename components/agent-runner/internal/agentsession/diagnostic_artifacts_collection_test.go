package agentsession

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

type diagnosticDurableTestCollector struct{ root string }

func (c diagnosticDurableTestCollector) Accept(ctx context.Context, _ sandboxdiagnostic.Request, artifact sandboxdiagnostic.ExecutionArtifact) (sandboxdiagnostic.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	if artifact.Digest != codemode.Digest(string(artifact.Body)) {
		return sandboxdiagnostic.Receipt{}, errors.New("artifact digest mismatch")
	}
	file, err := os.OpenFile(filepath.Join(c.root, artifact.ExecutionID+"-"+artifact.Phase), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	_, writeErr := file.Write(artifact.Body)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return sandboxdiagnostic.Receipt{}, err
	}
	return sandboxdiagnostic.Receipt{Digest: artifact.Digest}, nil
}

func startDiagnosticArtifactCollection(t *testing.T, manager *Manager, request sandboxdiagnostic.Request) func() {
	t.Helper()
	server := httptest.NewTLSServer(sandboxdiagnostic.NewHandlerWithArtifacts(manager, func(context.Context, sandboxdiagnostic.Request) error { return nil }, manager.DiagnosticArtifacts()))
	client := (&sandboxdiagnostic.Client{HTTP: server.Client()}).WithCollector(diagnosticDurableTestCollector{root: t.TempDir()})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			if err := client.Collect(ctx, server.URL, request); err != nil {
				done <- err
				return
			}
			select {
			case <-ctx.Done():
				done <- nil
				return
			case <-ticker.C:
			}
		}
	}()
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			cancel()
			err := <-done
			server.Close()
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("artifact collection failed: %v", err)
			}
		})
	}
	t.Cleanup(cleanup)
	return cleanup
}
