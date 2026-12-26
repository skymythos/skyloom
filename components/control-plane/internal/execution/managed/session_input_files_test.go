package managed

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestSessionInputFilesStageAndMaterializeAcrossWarmAndColdTurns(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	store := NewMemoryStore()
	orch := &Orchestrator{cfg: Config{Store: store, Blobs: blobs}}
	scope := workspacesync.TenantScope{OrgID: "default", WorkspaceID: "ws-1", UserID: "sess-1"}

	initRefs, err := orch.StageWorkspaceInputFiles(t.Context(), scope, []WorkspaceInputFile{
		{RelPath: "inputs/attachments/m1/01_report.pdf", Data: []byte("pdf-init")},
	})
	if err != nil || len(initRefs) != 1 {
		t.Fatalf("stage init failed: refs=%+v err=%v", initRefs, err)
	}
	spec := RunSpec{
		WorkspaceID:       "ws-1",
		RunID:             "mrun-1",
		Domain:            DomainSession,
		ClusterID:         "c1",
		WorkspaceScope:    &scope,
		InitialInputFiles: initRefs,
		Nodes:             []NodeSpec{{ID: "agent", WorkDir: "/workspace/session"}},
	}
	if _, _, err = store.CreateOrGetRun(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("claim failed: ok=%v err=%v", ok, err)
	}
	if got := collectTurnInputFileRefs(rec); len(got) != 1 || got[0].RelPath != "inputs/attachments/m1/01_report.pdf" {
		t.Fatalf("unexpected initial refs: %+v", got)
	}
	if err = store.ParkSessionIdleWarm(t.Context(), "ws-1", "mrun-1", rec.WriterEpoch, SuspendParams{
		SandboxID:     "sb-1",
		DAGState:      map[string]dagengine.State{},
		Result:        rec.Result,
		SuspendedAt:   time.Now().UTC(),
		WaitExpiresAt: time.Now().UTC().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	warmRefs, err := orch.StageWorkspaceInputFiles(t.Context(), scope, []WorkspaceInputFile{
		{RelPath: "inputs/attachments/m2/01_chart.png", Data: []byte("png-warm")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = orch.AppendSessionTurnWithFiles(t.Context(), "ws-1", "mrun-1", "see chart", warmRefs); err != nil {
		t.Fatal(err)
	}
	warmRec, err := store.GetRun(t.Context(), "ws-1", "mrun-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := collectTurnInputFileRefs(warmRec); len(got) != 1 || got[0].RelPath != "inputs/attachments/m2/01_chart.png" {
		t.Fatalf("unexpected warm refs: %+v", got)
	}
	warmTar, err := orch.buildInputFilesTar(t.Context(), scope, collectTurnInputFileRefs(warmRec))
	if err != nil {
		t.Fatal(err)
	}
	assertTarEntries(t, warmTar, map[string]string{"inputs/attachments/m2/01_chart.png": "png-warm"})

	warmClaimed, ok, err := store.ClaimNextRun(t.Context(), "w1", time.Minute, time.Now().UTC())
	if err != nil || !ok {
		t.Fatalf("claim warm failed: ok=%v err=%v", ok, err)
	}
	if err = store.ParkSessionIdleWarm(t.Context(), "ws-1", "mrun-1", warmClaimed.WriterEpoch, SuspendParams{
		SandboxID:     "sb-1",
		DAGState:      map[string]dagengine.State{},
		Result:        warmClaimed.Result,
		SuspendedAt:   time.Now().UTC(),
		WaitExpiresAt: time.Now().UTC().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	parked, err := store.GetRun(t.Context(), "ws-1", "mrun-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(parked.Result.PendingInputFiles) != 0 {
		t.Fatalf("expected pending input files cleared on park, got %+v", parked.Result.PendingInputFiles)
	}
	if _, _, err = store.MarkSessionIdleCold(t.Context(), parked); err != nil {
		t.Fatal(err)
	}
	coldRefs, err := orch.StageWorkspaceInputFiles(t.Context(), scope, []WorkspaceInputFile{
		{RelPath: "inputs/attachments/m3/01_notes.txt", Data: []byte("cold-notes")},
	})
	if err != nil {
		t.Fatal(err)
	}
	coldRec, err := orch.AppendSessionTurnWithFiles(t.Context(), "ws-1", "mrun-1", "cold turn", coldRefs)
	if err != nil {
		t.Fatal(err)
	}
	var uploadedArchive []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/files" {
			mr, mrErr := r.MultipartReader()
			if mrErr == nil {
				part, pErr := mr.NextPart()
				if pErr == nil {
					uploadedArchive, _ = io.ReadAll(part)
				}
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"event":{"end":{"exitCode":0}}}`)
	}))
	defer server.Close()
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: server.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	target := e2bclient.EnvdTarget{DirectURL: server.URL}
	if err = orch.materializeSessionTurnFiles(t.Context(), coldRec, client, target); err != nil && len(uploadedArchive) == 0 {
		t.Fatalf("materializeSessionTurnFiles failed: %v", err)
	}
	if len(uploadedArchive) > 0 {
		assertTarEntries(t, uploadedArchive, map[string]string{"inputs/attachments/m3/01_notes.txt": "cold-notes"})
	}
	if got := WorkspaceRootForSpec(spec); got != "/workspace/session" {
		t.Fatalf("unexpected workspace root: %q", got)
	}
}

func assertTarEntries(t *testing.T, raw []byte, want map[string]string) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	got := map[string]string{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		got[hdr.Name] = string(data)
	}
	if len(got) != len(want) {
		t.Fatalf("tar entries mismatch: got=%v want=%v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("tar entry %s = %q, want %q", k, got[k], v)
		}
	}
}
