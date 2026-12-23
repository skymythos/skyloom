package diagnosticexecution_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	diagnosticexecution "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

type journalProvider struct {
	journal *codemode.Journal
	scope   diagnosticexecution.Scope
}

func (p journalProvider) List(_ context.Context, request sandboxdiagnostic.Request, _ string) (sandboxdiagnostic.ArtifactPage, error) {
	if diagnosticexecution.ScopeOf(request) != p.scope {
		return sandboxdiagnostic.ArtifactPage{}, diagnosticexecution.ErrDenied
	}
	records, err := p.journal.ListRecords()
	if err != nil {
		return sandboxdiagnostic.ArtifactPage{}, err
	}
	page := sandboxdiagnostic.ArtifactPage{Artifacts: []sandboxdiagnostic.ArtifactRef{}}
	for _, record := range records {
		for _, phase := range []string{"accepted", "terminal"} {
			raw, digest, readErr := p.journal.Artifact(record.ID, phase)
			if readErr != nil {
				continue
			}
			ok, ackErr := p.journal.IsAcknowledged(record.ID, phase)
			if ackErr != nil {
				return page, ackErr
			}
			if !ok {
				page.Artifacts = append(page.Artifacts, sandboxdiagnostic.ArtifactRef{ExecutionID: record.ID, Phase: phase, Digest: digest, Size: len(raw)})
			}
		}
	}
	return page, nil
}

func (p journalProvider) Read(_ context.Context, request sandboxdiagnostic.Request, ref sandboxdiagnostic.ArtifactRef, offset, limit int) (sandboxdiagnostic.ArtifactChunk, error) {
	if diagnosticexecution.ScopeOf(request) != p.scope {
		return sandboxdiagnostic.ArtifactChunk{}, diagnosticexecution.ErrDenied
	}
	raw, digest, err := p.journal.Artifact(ref.ExecutionID, ref.Phase)
	if err != nil || digest != ref.Digest || offset < 0 || offset >= len(raw) {
		return sandboxdiagnostic.ArtifactChunk{}, diagnosticexecution.ErrInvalid
	}
	end := min(offset+limit, len(raw))
	return sandboxdiagnostic.ArtifactChunk{ArtifactRef: ref, Offset: offset, Data: raw[offset:end], EOF: end == len(raw)}, nil
}

func (p journalProvider) Acknowledge(_ context.Context, request sandboxdiagnostic.Request, ref sandboxdiagnostic.ArtifactRef, receipt sandboxdiagnostic.Receipt) error {
	if diagnosticexecution.ScopeOf(request) != p.scope || receipt.Digest != ref.Digest {
		return diagnosticexecution.ErrDenied
	}
	return p.journal.Acknowledge(ref.ExecutionID, ref.Phase, receipt.Digest)
}

func diagnosticMTLS(t *testing.T, handler http.Handler) (string, *http.Client) {
	t.Helper()
	now := time.Now()
	authority, err := sandboxidentity.NewAuthority(now.Add(-time.Minute), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := authority.PEM()
	target := sandboxidentity.Identity{Kind: "task", ID: "task", Generation: 2}
	serverCert, serverKey := issueDiagnosticCertificate(t, authority, target, []net.IP{net.ParseIP("127.0.0.1")}, now)
	clientCert, clientKey := issueDiagnosticCertificate(t, authority, sandboxidentity.Identity{Kind: "control-plane", ID: "cp", Generation: 1}, nil, now)
	serverTLS, err := sandboxidentity.ServerTLS(root, serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	clientTLS, err := sandboxidentity.ClientTLS(root, clientCert, clientKey, target)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = serverTLS
	server.StartTLS()
	t.Cleanup(server.Close)
	transport := &http.Transport{TLSClientConfig: clientTLS}
	t.Cleanup(transport.CloseIdleConnections)
	return server.URL, &http.Client{Transport: transport, Timeout: 10 * time.Second}
}

func issueDiagnosticCertificate(t *testing.T, authority *sandboxidentity.Authority, identity sandboxidentity.Identity, ips []net.IP, now time.Time) ([]byte, []byte) {
	t.Helper()
	csr, key, err := sandboxidentity.NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := authority.IssueCSR(csr, identity, ips, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func TestRealNodeMTLSPersistsSourceBeforeQueryAndTerminalBeforeReturn(t *testing.T) {
	repository, _ := postgresFixture(t)
	service, _, request := fixtureService(repository)
	request.Question = "check current task"
	journal, err := codemode.NewJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	journal.RequireACK = true
	scope := diagnosticexecution.ScopeOf(request)
	identity, _ := json.Marshal(scope)
	var queried atomic.Int32
	executor := sandboxdiagnostic.ExecutorFunc(func(ctx context.Context, input sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		_, result, runErr := journal.Execute(ctx, string(identity), codemode.Runner{}, codemode.Request{Code: `export default async (_,d) => await d.inspectTask({})`, Input: json.RawMessage(`{}`)}, codemode.Tools{"inspectTask": func(callCtx context.Context, _ json.RawMessage) (json.RawMessage, error) {
			receipts, listErr := service.List(callCtx, scope, "", 10)
			if listErr != nil || len(receipts) != 1 || !receipts[0].Ready || receipts[0].Phase != "accepted" {
				return nil, errors.New("Node started without durable acceptance")
			}
			queried.Add(1)
			return json.RawMessage(`{"status":"completed"}`), nil
		}})
		if runErr != nil {
			return sandboxdiagnostic.Report{}, runErr
		}
		if !result.Collected {
			return sandboxdiagnostic.Report{}, errors.New("terminal not durably collected")
		}
		return sandboxdiagnostic.Report{DelegationID: input.DelegationID, ContextID: input.ContextID, Target: input.Target, Status: result.Status, Text: "verified"}, nil
	})
	handler := sandboxdiagnostic.NewHandlerWithArtifacts(executor, func(_ context.Context, input sandboxdiagnostic.Request) error {
		if diagnosticexecution.ScopeOf(input) != scope {
			return diagnosticexecution.ErrDenied
		}
		return nil
	}, journalProvider{journal: journal, scope: scope})
	endpoint, httpClient := diagnosticMTLS(t, handler)
	client := (&sandboxdiagnostic.Client{HTTP: httpClient}).WithCollector(service)
	report, err := client.Diagnose(t.Context(), endpoint, request)
	if err != nil || report.Status != "completed" || queried.Load() != 1 {
		t.Fatalf("real diagnostic: %#v queries=%d %v", report, queried.Load(), err)
	}
	receipts, err := service.List(t.Context(), scope, "", 10)
	if err != nil || len(receipts) != 2 {
		t.Fatalf("durable receipts: %#v %v", receipts, err)
	}
	for _, receipt := range receipts {
		if !receipt.Ready {
			t.Fatal("diagnostic returned before persistence")
		}
		acknowledged, ackErr := journal.IsAcknowledged(receipt.ExecutionID, receipt.Phase)
		if ackErr != nil || !acknowledged {
			t.Fatalf("ACK not durable: %v", ackErr)
		}
	}
}
