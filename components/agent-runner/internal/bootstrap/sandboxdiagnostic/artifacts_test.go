package sandboxdiagnostic

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	protocol "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type diagnosticArtifactExecutor struct {
	protocol.Executor
	provider protocol.ArtifactProvider
}

func (e diagnosticArtifactExecutor) DiagnosticArtifacts() protocol.ArtifactProvider {
	return e.provider
}

type diagnosticArtifactListProvider struct {
	protocol.ArtifactProvider
	calls atomic.Int32
}

func (p *diagnosticArtifactListProvider) List(context.Context, protocol.Request, string) (protocol.ArtifactPage, error) {
	p.calls.Add(1)
	return protocol.ArtifactPage{Artifacts: []protocol.ArtifactRef{}}, nil
}

func TestDiagnosticArtifactProviderUsesExistingMTLSAndAuthorization(t *testing.T) {
	authority, env, identity := diagnosticEnvironment(t)
	management := http.NewServeMux()
	provider := &diagnosticArtifactListProvider{}
	executor := diagnosticArtifactExecutor{Executor: diagnosticTestExecutor(), provider: provider}
	var authorized atomic.Bool
	authorized.Store(true)
	server, err := Configure(mapLookup(env), identity, executor, func(context.Context, protocol.Request) error {
		if !authorized.Load() {
			return io.EOF
		}
		return nil
	}, management)
	if err != nil {
		t.Fatal(err)
	}
	installDiagnosticCertificate(t, management, authority, env, identity)
	address, stop := startDiagnosticServerGroup(t, server)
	defer stop()
	client := diagnosticTLSClient(t, authority, identity)
	defer client.CloseIdleConnections()
	request := protocol.Request{DelegationID: "diagnostic-1", ContextID: "context-1", UserID: "user-1",
		Target: protocol.Target{Kind: identity.Kind, ID: identity.ID, WorkspaceID: "workspace-1", Generation: identity.Generation}}
	endpoint := "https://" + address + A2APath
	if body := diagnosticArtifactListCall(t, client, endpoint, request, "user-1"); bytes.Contains(body, []byte(`"error"`)) || provider.calls.Load() != 1 {
		t.Fatalf("provider not reached through mTLS: %s", body)
	}
	authorized.Store(false)
	if body := diagnosticArtifactListCall(t, client, endpoint, request, "user-1"); !bytes.Contains(body, []byte(`"error"`)) || provider.calls.Load() != 1 {
		t.Fatalf("revoked request reached provider: %s", body)
	}
	authorized.Store(true)
	if body := diagnosticArtifactListCall(t, client, endpoint, request, "user-other"); !bytes.Contains(body, []byte(`"error"`)) || provider.calls.Load() != 1 {
		t.Fatalf("wrong caller reached provider: %s", body)
	}
	if diagnosticArtifacts(diagnosticTestExecutor()) != nil {
		t.Fatal("legacy executor acquired provider")
	}
}

func diagnosticArtifactListCall(t *testing.T, client *http.Client, endpoint string, request protocol.Request, user string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": request.DelegationID, "method": "fusion/diagnosticArtifacts/list", "params": map[string]any{"request": request}})
	if err != nil {
		t.Fatal(err)
	}
	httpRequest, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	httpRequest.Header.Set(protocol.UserHeader, user)
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := client.Do(httpRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s err=%v", response.StatusCode, body, err)
	}
	return body
}
