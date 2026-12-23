package managed

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestWorkspaceTarSyncExcludesSecretsAndHydratesFromS3(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	writeEntry := func(name, content string) {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))})
		_, _ = tw.Write([]byte(content))
	}
	writeEntry("./src/app.py", "print('hello route a')")
	writeEntry("./outputs/report.md", "# Diagnosis")
	writeEntry("./.ssh/id_ed25519", "PRIVATE-KEY-MUST-NOT-SYNC")
	_ = tw.Close()
	_ = gz.Close()

	files, err := unpackWorkspaceTarToLocalFiles(buf.Bytes())
	if err != nil {
		t.Fatalf("unpackWorkspaceTarToLocalFiles: %v", err)
	}
	blobs := transcriptstore.NewMemoryBlobSink()
	engine := workspacesync.NewSyncEngine(blobs)
	scope := workspacesync.TenantScope{OrgID: "org1", WorkspaceID: "ws1", UserID: "u1"}
	syncRes, err := engine.SyncIncremental(t.Context(), scope, 1, 1, nil, files)
	if err != nil {
		t.Fatalf("SyncIncremental: %v", err)
	}
	if syncRes.ExcludedFiles != 1 || syncRes.UploadedFiles != 2 {
		t.Fatalf("expected 1 excluded (.ssh) and 2 uploaded, got %+v", syncRes)
	}
	orch := &Orchestrator{cfg: Config{Blobs: blobs}}
	got, err := orch.ReadWorkspaceFileFromS3(t.Context(), scope, workspacesync.LayerArtifacts, "outputs/report.md")
	if err != nil || string(got) != "# Diagnosis" {
		t.Fatalf("ReadWorkspaceFileFromS3 = (%q, %v)", string(got), err)
	}
	restoreTar, err := buildWorkspaceRestoreTar(t.Context(), engine, syncRes.Manifest.Files)
	if err != nil || len(restoreTar) == 0 {
		t.Fatalf("buildWorkspaceRestoreTar: len=%d err=%v", len(restoreTar), err)
	}
	if bytes.Contains(restoreTar, []byte("PRIVATE-KEY-MUST-NOT-SYNC")) {
		t.Fatal("excluded .ssh key leaked into restore tar")
	}
}

func TestResolveManagedTokenCapacitiesDefaultsForPiAndDeepSeek(t *testing.T) {
	t.Parallel()
	for _, rt := range []struct {
		id       string
		protocol string
		modelID  string
		homeEnv  string
	}{
		{"claude", agentruntime.ProtocolAnthropicMessages, "claude-sonnet-4-5", "CLAUDE_CONFIG_DIR"},
		{"codex", agentruntime.ProtocolOpenAIResponses, "gpt-5.4", "CODEX_HOME"},
		{"pi", agentruntime.ProtocolOpenAIChatCompletions, "gpt-5.4", "PI_CODING_AGENT_DIR"},
		{"deepseek", agentruntime.ProtocolOpenAIChatCompletions, "deepseek-reasoner", "DSH_HOME"},
	} {
		ctxWin, maxOut := resolveManagedTokenCapacities(rt.id, ModelSpec{
			ModelID: rt.modelID, Protocol: rt.protocol, BaseURL: "http://cp:8086/internal/managed-llm/fmg_test", APIKeyEnv: "FUSION_LLM_API_KEY",
		})
		cfg, err := agentruntime.Configure(rt.id, agentruntime.ModelConfiguration{
			ModelID:             rt.modelID,
			BaseURL:             "http://cp:8086/internal/managed-llm/fmg_test",
			Protocol:            rt.protocol,
			APIKeyEnv:           "FUSION_LLM_API_KEY",
			ContextWindowTokens: ctxWin,
			MaxOutputTokens:     maxOut,
		})
		if err != nil {
			t.Fatalf("Configure(%s): %v", rt.id, err)
		}
		if cfg.Environment[rt.homeEnv] != "${CONFIG_DIR}" || len(cfg.Files) == 0 {
			t.Fatalf("Configure(%s) env=%v files=%d", rt.id, cfg.Environment, len(cfg.Files))
		}
	}
}

func FuzzMCPToolPolicyAndApproval(f *testing.F) {
	f.Add("bash", "deny", "allow", " bash ", "read_file")
	f.Add("write_file", "ask", "deny", "", "\t")
	f.Add("git_status", "invalid", "", "git_status", "grep")

	f.Fuzz(func(t *testing.T, toolName, toolPolicy, defaultPolicy, approved1, approved2 string) {
		set := &ToolPolicySet{
			Default: ToolPolicy(defaultPolicy),
			Tools: map[string]ToolPolicy{
				toolName: ToolPolicy(toolPolicy),
			},
		}
		cloned := cloneToolPolicySet(set)
		if cloned == nil || cloned.Evaluate(toolName) != set.Evaluate(toolName) {
			t.Fatalf("cloned policy mismatch")
		}
		defs := []mcpToolDefinition{
			{Name: toolName},
			{Name: approved2},
		}
		filtered := filterAllowedTools(defs, cloned)
		for _, item := range filtered {
			if cloned.Evaluate(item.Name) == ToolPolicyDeny {
				t.Fatalf("filterAllowedTools retained denied tool %q", item.Name)
			}
		}
		grant := toolApprovalGrant{ApprovalID: "a", ServerName: approved1, ToolName: approved2, ArgumentsHash: "hash"}
		if grant.matches(approved1, toolName, "hash") != (approved2 == toolName) {
			t.Fatal("grant matched a different tool")
		}
	})
}

func TestWorkspaceRejectsIncompleteSnapshot(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/connect+json")
		writeConnectEvent(w, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}}})
		writeConnectRawFrame(w, 0x02, []byte(`{}`))
	}))
	defer srv.Close()
	client, err := e2bclient.NewClient(e2bclient.Config{APIURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := collectSandboxWorkspaceFiles(t.Context(), client, e2bclient.EnvdTarget{DirectURL: srv.URL}, "/workspace"); err == nil {
		t.Fatal("empty process output treated as complete snapshot")
	}
	raw, err := buildWorkspaceRestoreTar(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := unpackWorkspaceTarToLocalFiles(raw); err != nil {
		t.Fatalf("valid empty workspace: %v", err)
	}
	if _, err := unpackWorkspaceTarToLocalFiles(raw[:len(raw)-1]); err == nil {
		t.Fatal("truncated gzip accepted")
	}
}

func TestSessionWorkspaceRestoresLatestFileSetWithoutGit(t *testing.T) {
	t.Parallel()
	client, target := localSnapshotEnvd(t)
	root := snapshotTestTempDir(t)
	spec := RunSpec{Domain: DomainSession, WorkspaceScope: &workspacesync.TenantScope{OrgID: "org", WorkspaceID: "ws", UserID: "session"}, Nodes: []NodeSpec{{ID: "chat", WorkDir: root}}}
	rec := RunRecord{Domain: DomainSession, WorkspaceID: "ws", RunID: "session", SandboxIncarnation: 1, Spec: spec}
	ctx := t.Context()
	o := &Orchestrator{}
	if err := o.flushWorkspaceToS3Err(ctx, client, target, &rec, spec); err == nil {
		t.Fatal("missing storage treated as a persisted snapshot")
	}
	o.cfg.Blobs = transcriptstore.NewMemoryBlobSink()
	if err := o.flushWorkspaceToS3Err(ctx, nil, target, &rec, spec); err == nil {
		t.Fatal("missing client treated as a persisted snapshot")
	}
	writeSnapshotTestFile(t, root, "removed.txt", "gone")
	writeSnapshotTestFile(t, root, "current.txt", "keep")
	if err := o.flushWorkspaceToS3Err(ctx, client, target, &rec, spec); err != nil {
		t.Fatal(err)
	}
	first := rec.Result.CheckpointID
	if err := os.Remove(filepath.Join(root, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	if err := o.flushWorkspaceToS3Err(ctx, client, target, &rec, spec); err != nil {
		t.Fatal(err)
	}
	latest, err := o.workspaceBaseline(ctx, rec, spec)
	if err != nil || latest.ParentID != first || len(latest.Files) != 1 || latest.Files[0].RelPath != "current.txt" {
		t.Fatalf("latest: %+v %v", latest, err)
	}
	next := snapshotTestTempDir(t)
	spec.Nodes[0].WorkDir = next
	writeSnapshotTestFile(t, next, "template.txt", "untouched")
	if err := o.restoreWorkspaceFromS3(ctx, client, target, rec, spec); err != nil {
		t.Fatal(err)
	}
	assertSnapshotTestFile(t, next, "removed.txt", "")
	assertSnapshotTestFile(t, next, "current.txt", "keep")
	assertSnapshotTestFile(t, next, "template.txt", "untouched")
}

type restoreReadFailure struct {
	transcriptstore.BlobSink
	key string
	err error
}

func (f restoreReadFailure) GetSegment(ctx context.Context, key string) (io.ReadCloser, error) {
	if f.key == "" || key == f.key {
		return nil, f.err
	}
	return f.BlobSink.GetSegment(ctx, key)
}

func TestColdSessionRetriesManifestReadAfterTakeover(t *testing.T) {
	t.Parallel()
	t.Run("memory", func(t *testing.T) { exerciseColdReadTakeover(t, NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { exerciseColdReadTakeover(t, openIsolatedPGStore(t)) })
}

func exerciseColdReadTakeover(t *testing.T, db Store) {
	t.Helper()
	ctx := t.Context()
	spec := warmSnapshotTestSpec("cold-read-retry")
	spec.Nodes[0].Env = map[string]string{"TEST_CREDENTIAL": "cold-credential"}
	secrets := sessionTestSecrets(t, db)
	_, server := newMockSessionE2BServer(t)
	blobs := transcriptstore.NewMemoryBlobSink()
	turns := 0
	o, err := NewOrchestrator(Config{
		Store: db, Pool: newSessionTestPool(t, spec.ClusterID, server), Blobs: blobs, Secrets: secrets,
		NodeExecutor: func(_ context.Context, _ RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node NodeSpec) (NodeResult, error) {
			turns++
			return NodeResult{NodeID: node.ID, State: string(StateCompleted)}, nil
		},
	})
	mustPGNoErr(t, err, "create orchestrator")
	_, err = o.SubmitSession(ctx, spec)
	mustPGNoErr(t, err, "submit session")
	_, err = o.ProcessOne(ctx)
	mustPGNoErr(t, err, "first turn")
	if n, err := o.DemoteExpiredIdleWarm(ctx, time.Now().Add(time.Hour)); n != 1 || err != nil {
		t.Fatalf("demote warm session: %d %v", n, err)
	}
	cold, err := o.AppendSessionTurn(ctx, spec.WorkspaceID, spec.RunID, "restore")
	mustPGNoErr(t, err, "queue second turn")
	o.cfg.Blobs = restoreReadFailure{BlobSink: blobs, err: io.ErrUnexpectedEOF}
	if ok, err := o.ProcessOne(ctx); !ok || !retryableDAGFailure(err) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("claim=%t, expected retryable read error, got %v", ok, err)
	}
	rec, err := o.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read suspended restore")
	if turns != 1 || rec.State != StateRunning || rec.SandboxID != "" ||
		rec.Result.CheckpointID == "" || rec.Result.CheckpointID != cold.Result.CheckpointID || rec.Result.PendingInput != "restore" {
		t.Fatalf("lost checkpoint or advanced turn on dependency failure: %+v", rec)
	}
	hydrated := rec.Spec.RedactedCopy()
	mustPGNoErr(t, secrets.HydrateRunSpec(ctx, &hydrated), "recover credentials after read failure")
	if hydrated.Nodes[0].Env["TEST_CREDENTIAL"] != spec.Nodes[0].Env["TEST_CREDENTIAL"] {
		t.Fatal("cold restore lost credentials")
	}
	err = db.RenewLease(ctx, rec.WorkspaceID, rec.RunID, rec.LeaseOwner, rec.WriterEpoch, time.Now().Add(-time.Minute))
	mustPGNoErr(t, err, "expire lease")
	o.cfg.Blobs = blobs
	_, err = o.ProcessOne(ctx)
	mustPGNoErr(t, err, "restore on takeover")
	resumed, err := o.GetRun(ctx, spec.WorkspaceID, spec.RunID)
	mustPGNoErr(t, err, "read restored session")
	if turns != 2 || resumed.WaitKind != WaitKindIdleWarm || resumed.WriterEpoch <= rec.WriterEpoch || resumed.Result.TurnCount != 2 {
		t.Fatalf("turn was not resumed once: %+v", resumed)
	}
}

func TestColdSessionSeparatesFileReadErrorsFromCorruption(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	spec := warmSnapshotTestSpec("cold-file-restore")
	spec.Nodes[0].WorkDir = snapshotTestTempDir(t)
	client, target := localSnapshotEnvd(t)
	writeSnapshotTestFile(t, spec.Nodes[0].WorkDir, "data", "ok")
	rec := RunRecord{Domain: DomainSession, Spec: spec, SandboxIncarnation: 1}
	blobs := transcriptstore.NewMemoryBlobSink()
	o := &Orchestrator{cfg: Config{Blobs: blobs}}
	mustPGNoErr(t, o.flushWorkspaceToS3Err(ctx, client, target, &rec, spec), "save workspace")
	manifest, err := o.workspaceBaseline(ctx, rec, spec)
	mustPGNoErr(t, err, "load snapshot")
	key := manifest.Files[0].ObjectKey
	spec.Nodes[0].WorkDir = snapshotTestTempDir(t)
	restore := func() error { return o.restoreWorkspaceFromS3(ctx, client, target, rec, spec) }
	o.cfg.Blobs = restoreReadFailure{BlobSink: blobs, key: key, err: io.ErrUnexpectedEOF}
	if err := restore(); !errors.Is(err, io.ErrUnexpectedEOF) || !retryableDAGFailure(err) {
		t.Fatalf("file read failure: %v", err)
	}
	o.cfg.Blobs = restoreReadFailure{BlobSink: blobs, key: key, err: transcriptstore.ErrObjectNotFound}
	if err := restore(); !errors.Is(err, errDAGOutcomeUnknown) || retryableDAGFailure(err) {
		t.Fatalf("missing file: %v", err)
	}
	o.cfg.Blobs = blobs
	mustPGNoErr(t, blobs.PutSegment(ctx, key, []byte("no")), "corrupt saved file")
	if err := restore(); !errors.Is(err, workspacesync.ErrDigestMismatch) || !errors.Is(err, errDAGOutcomeUnknown) || retryableDAGFailure(err) {
		t.Fatalf("corrupt file: %v", err)
	}
	assertSnapshotTestFile(t, spec.Nodes[0].WorkDir, "data", "")
}
