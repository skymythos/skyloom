package localconnector_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/localconnectortest"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func setupPairedServiceForJobs(t *testing.T, userID string, dirs []localconnector.DispatchedDirectory) (*localconnector.Service, string) {
	t.Helper()
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, localconnector.NewHub(), func(context.Context, string) (string, error) { return localconnector.TierCompanion, nil })
	localconnector.SetServiceJobTimings(svc, 2*time.Second, 40*time.Millisecond, 2*time.Second)

	pairing, err := svc.CreatePairing(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	exchanged, err := svc.ExchangeDevice(t.Context(), pairing.Code, localconnector.DeviceMeta{
		DeviceID: "dev-jobs", DeviceName: "MacBook", OS: "darwin", Arch: "arm64",
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := svc.Status(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveWorkspaces(t.Context(), userID, st.Revision, dirs); err != nil {
		t.Fatal(err)
	}
	return svc, exchanged.Token
}

func TestExecuteJobOfflineWaitingOnlineThenDispatchAndComplete(t *testing.T) {
	dir := localconnector.DispatchedDirectory{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge", Label: "LoopForge"}
	svc, token := setupPairedServiceForJobs(t, "user-offline", []localconnector.DispatchedDirectory{dir})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeTunnel(w, r)
	}))
	defer server.Close()

	type resultErr struct {
		res localconnector.JobResult
		err error
	}
	done := make(chan resultErr, 1)
	go func() {
		res, err := svc.ExecuteJob(t.Context(), localconnector.ExecuteJobRequest{
			UserID: "user-offline", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
			TurnID: "turn-1", SourceCallID: "call-1", DirectoryID: "ws-loop",
			Command: "go", Args: []string{"test", "./..."},
		})
		done <- resultErr{res: res, err: err}
	}()

	// Wait until waiting_online job row is persisted while device is offline.
	expectedJobID := localconnector.ComputeJobID("user-offline", "turn-1", "call-1", localconnector.ComputeJobArgsSHA256("ws-loop", "go", []string{"test", "./..."}))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if j, err := localconnector.ServiceRepo(svc).GetJob(t.Context(), "user-offline", expectedJobID); err == nil && j.State == localconnector.JobStateWaitingOnline {
			break
		}
		runtime.Gosched()
	}

	// Bring device online over WSS.
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/connector/v1/tunnel"
	conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	var initFrame localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &initFrame); err != nil {
		t.Fatal(err)
	}

	var startCount atomic.Int32
	go func() {
		for {
			var f localconnector.Frame
			if readErr := wsjson.Read(context.Background(), conn, &f); readErr != nil {
				return
			}
			if f.Type != "rpc_request" || f.Method != "job.start" {
				continue
			}
			startCount.Add(1)
			var in struct {
				JobID       string `json:"jobId"`
				WorkspaceID string `json:"workspaceId"`
				Command     string `json:"command"`
				ArgsSHA256  string `json:"argsSha256"`
			}
			_ = json.Unmarshal(f.Params, &in)
			res, _ := json.Marshal(localconnector.JobStatusPayload{
				JobID: in.JobID, WorkspaceID: in.WorkspaceID, Command: in.Command, ArgsSHA256: in.ArgsSHA256,
				State: localconnector.JobStateSucceeded, ExitCode: 0, StdoutTail: "PASS\n", StderrTail: "",
			})
			_ = wsjson.Write(context.Background(), conn, localconnector.Frame{Type: "rpc_response", ID: f.ID, Result: res})
		}
	}()

	got := <-done
	if got.err != nil || got.res.JobID != expectedJobID || got.res.Stdout != "PASS\n" || startCount.Load() != 1 {
		t.Fatalf("ExecuteJob = (%+v, %v), starts=%d", got.res, got.err, startCount.Load())
	}

	// Replaying with the same SourceCallID hits persisted terminal result without touching device.
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
	replayRes, replayErr := svc.ExecuteJob(t.Context(), localconnector.ExecuteJobRequest{
		UserID: "user-offline", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-1", SourceCallID: "call-1", DirectoryID: "ws-loop",
		Command: "go", Args: []string{"test", "./..."},
	})
	if replayErr != nil || replayRes.Stdout != "PASS\n" || startCount.Load() != 1 {
		t.Fatalf("replay = (%+v, %v), starts=%d", replayRes, replayErr, startCount.Load())
	}

	// Same SourceCallID with altered args returns ErrJobConflict.
	if _, err := svc.ExecuteJob(t.Context(), localconnector.ExecuteJobRequest{
		UserID: "user-offline", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-1", SourceCallID: "call-1", DirectoryID: "ws-loop",
		Command: "rm", Args: []string{"-rf", "tmp"},
	}); !errors.Is(err, localconnector.ErrJobConflict) {
		t.Fatalf("conflicting replay = %v, want ErrJobConflict", err)
	}
}

func TestExecuteJobReconnectSyncTransientDisconnectAndCancel(t *testing.T) {
	dir := localconnector.DispatchedDirectory{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge", Label: "LoopForge"}
	svc, token := setupPairedServiceForJobs(t, "user-sync", []localconnector.DispatchedDirectory{dir})

	var connNum atomic.Int32
	var startAttachOnly []bool
	var mu sync.Mutex
	cancelledOnDevice := make(chan string, 1)
	startedCh := make(chan struct{}, 4)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeTunnel(w, r)
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/connector/v1/tunnel"

	var writeMu sync.Mutex
	writeConn := func(conn *websocket.Conn, f localconnector.Frame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return wsjson.Write(context.Background(), conn, f)
	}

	dialAndServe := func(mode string) *websocket.Conn {
		conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
		})
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		var initFrame localconnector.Frame
		if err := wsjson.Read(t.Context(), conn, &initFrame); err != nil {
			t.Fatal(err)
		}
		connIdx := connNum.Add(1)
		go func() {
			for {
				var f localconnector.Frame
				if err := wsjson.Read(context.Background(), conn, &f); err != nil {
					return
				}
				if f.Type != "rpc_request" {
					continue
				}
				switch f.Method {
				case "job.start":
					var in struct {
						JobID, WorkspaceID, Command, ArgsSHA256 string
						AttachOnly                              bool `json:"attachOnly"`
					}
					_ = json.Unmarshal(f.Params, &in)
					mu.Lock()
					startAttachOnly = append(startAttachOnly, in.AttachOnly)
					mu.Unlock()
					res, _ := json.Marshal(localconnector.JobStatusPayload{
						JobID: in.JobID, WorkspaceID: in.WorkspaceID, Command: in.Command, ArgsSHA256: in.ArgsSHA256,
						State: localconnector.JobStateRunning, ExitCode: 0, StdoutTail: "step1\n",
					})
					_ = writeConn(conn, localconnector.Frame{Type: "rpc_response", ID: f.ID, Result: res})
					select {
					case startedCh <- struct{}{}:
					default:
					}
					if connIdx != 1 || mode != "drop-and-sync" {
						break
					}
					// Drop tunnel shortly after reporting running.
					dropTimer := time.NewTimer(25 * time.Millisecond)
					<-dropTimer.C
					_ = conn.Close(websocket.StatusInternalError, "wifi down")
					return
				case "job.poll":
					var in struct{ JobID string }
					_ = json.Unmarshal(f.Params, &in)
					res, _ := json.Marshal(localconnector.JobStatusPayload{JobID: in.JobID, State: localconnector.JobStateRunning})
					_ = writeConn(conn, localconnector.Frame{Type: "rpc_response", ID: f.ID, Result: res})
				case "job.cancel":
					var in struct{ JobID string }
					_ = json.Unmarshal(f.Params, &in)
					res, _ := json.Marshal(localconnector.JobStatusPayload{JobID: in.JobID, State: localconnector.JobStateCancelled, ExitCode: -1})
					_ = writeConn(conn, localconnector.Frame{Type: "rpc_response", ID: f.ID, Result: res})
					cancelledOnDevice <- in.JobID
				}
			}
		}()
		return conn
	}

	c1 := dialAndServe("drop-and-sync")
	req := localconnector.ExecuteJobRequest{
		UserID: "user-sync", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-2", SourceCallID: "call-2", DirectoryID: "ws-loop",
		Command: "make", Args: []string{"build"},
	}

	type resPair struct {
		res localconnector.JobResult
		err error
	}
	resCh := make(chan resPair, 1)
	go func() {
		res, err := svc.ExecuteJob(t.Context(), req)
		resCh <- resPair{res: res, err: err}
	}()

	// Wait until c1 drops and service sees offline.
	deadline := time.Now().Add(2 * time.Second)
	for localconnector.ServiceHub(svc).IsOnline("user-sync") && time.Now().Before(deadline) {
		runtime.Gosched()
	}

	// Reconnect on c2 and send job.sync with terminal state.
	c2 := dialAndServe("sync-finish")
	defer func() { _ = c2.CloseNow(); _ = c1.CloseNow() }()
	syncParams, _ := json.Marshal(map[string]any{
		"jobs": []localconnector.JobStatusPayload{{
			JobID:       localconnector.ComputeJobID("user-sync", "turn-2", "call-2", localconnector.ComputeJobArgsSHA256("ws-loop", "make", []string{"build"})),
			WorkspaceID: "ws-loop", Command: "make",
			ArgsSHA256: localconnector.ComputeJobArgsSHA256("ws-loop", "make", []string{"build"}),
			State:      localconnector.JobStateSucceeded, ExitCode: 0, StdoutTail: "built\n",
		}},
	})
	if err := writeConn(c2, localconnector.Frame{Type: "device_rpc_request", ID: "sync-1", Method: "job.sync", Params: syncParams}); err != nil {
		t.Fatal(err)
	}
	res := <-resCh
	if res.err != nil || res.res.Stdout != "built\n" {
		t.Fatalf("ExecuteJob after sync = (%+v, %v)", res.res, res.err)
	}
	mu.Lock()
	if len(startAttachOnly) == 0 || startAttachOnly[0] {
		mu.Unlock()
		t.Fatalf("unexpected startAttachOnly sequence: %+v", startAttachOnly)
	}
	mu.Unlock()

	// TurnLifetime distinction: transient call cancel keeps running job alive, whereas turn cancel sends job.cancel.
	turnCtx, cancelTurn := context.WithCancel(t.Context())
	callCtx, cancelCall := context.WithCancel(t.Context())
	req2 := localconnector.ExecuteJobRequest{
		UserID: "user-sync", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-3", SourceCallID: "call-3", DirectoryID: "ws-loop",
		Command: "make", Args: []string{"test"},
	}
	doneTransient := make(chan error, 1)
	go func() {
		_, err := svc.ExecuteJob(localconnector.WithTurnLifetime(callCtx, turnCtx), req2)
		doneTransient <- err
	}()
	select {
	case <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for job.start")
	}
	cancelCall()
	if err := <-doneTransient; !errors.Is(err, context.Canceled) {
		t.Fatalf("transient call cancel = %v, want Canceled", err)
	}
	select {
	case id := <-cancelledOnDevice:
		t.Fatalf("transient call disconnect must not cancel device job %s", id)
	default:
	}

	// Re-attach then cancel the Turn -> sends job.cancel to device.
	call2Ctx, cancelCall2 := context.WithCancel(t.Context())
	defer cancelCall2()
	doneTurn := make(chan error, 1)
	go func() {
		_, err := svc.ExecuteJob(localconnector.WithTurnLifetime(call2Ctx, turnCtx), req2)
		doneTurn <- err
	}()
	select {
	case <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for job.start re-attach")
	}
	cancelTurn()
	cancelCall2()
	turnErr := <-doneTurn
	select {
	case <-cancelledOnDevice:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected job.cancel on Turn cancellation (doneTurn err=%v, online=%v)", turnErr, localconnector.ServiceHub(svc).IsOnline("user-sync"))
	}
}

func TestExecuteJobFallsBackToLegacyProcExecOnUnsupportedMethod(t *testing.T) {
	dir := localconnector.DispatchedDirectory{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge", Label: "LoopForge"}
	svc, token := setupPairedServiceForJobs(t, "user-legacy", []localconnector.DispatchedDirectory{dir})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeTunnel(w, r)
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/connector/v1/tunnel"
	conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	var initFrame localconnector.Frame
	if err := wsjson.Read(t.Context(), conn, &initFrame); err != nil {
		t.Fatal(err)
	}

	var legacyExecCalls atomic.Int32
	go func() {
		for {
			var f localconnector.Frame
			if err := wsjson.Read(context.Background(), conn, &f); err != nil {
				return
			}
			if f.Type != "rpc_request" {
				continue
			}
			if f.Method == "job.start" {
				_ = wsjson.Write(context.Background(), conn, localconnector.Frame{
					Type:  "rpc_response",
					ID:    f.ID,
					Error: &localconnector.RPCError{Code: "unsupported_method", Message: "job.start"},
				})
				continue
			}
			if f.Method != "proc.exec" {
				continue
			}
			legacyExecCalls.Add(1)
			var in struct {
				Command string `json:"command"`
			}
			_ = json.Unmarshal(f.Params, &in)
			if in.Command == "missing-cmd" {
				_ = wsjson.Write(context.Background(), conn, localconnector.Frame{
					Type:  "rpc_response",
					ID:    f.ID,
					Error: &localconnector.RPCError{Code: "failed", Message: `exec: "missing-cmd": executable file not found in $PATH`},
				})
				continue
			}
			res, _ := json.Marshal(map[string]any{"exitCode": 0, "stdout": "go version go1.27.4 darwin/arm64\n", "stderr": ""})
			_ = wsjson.Write(context.Background(), conn, localconnector.Frame{Type: "rpc_response", ID: f.ID, Result: res})
		}
	}()

	res, err := svc.ExecuteJob(t.Context(), localconnector.ExecuteJobRequest{
		UserID: "user-legacy", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-legacy-1", SourceCallID: "call-legacy-1", DirectoryID: "ws-loop",
		Command: "go", Args: []string{"version"},
	})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Stdout, "go1.27.4") || legacyExecCalls.Load() != 1 {
		t.Fatalf("legacy fallback = (%+v, %v), calls=%d", res, err, legacyExecCalls.Load())
	}

	// Replaying with the same SourceCallID must return persisted terminal state without a second proc.exec.
	replay, err := svc.ExecuteJob(t.Context(), localconnector.ExecuteJobRequest{
		UserID: "user-legacy", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-legacy-1", SourceCallID: "call-legacy-1", DirectoryID: "ws-loop",
		Command: "go", Args: []string{"version"},
	})
	if err != nil || replay.Stdout != res.Stdout || legacyExecCalls.Load() != 1 {
		t.Fatalf("legacy replay = (%+v, %v), calls=%d", replay, err, legacyExecCalls.Load())
	}

	// Legacy proc.exec missing-binary RPCError is translated to ExitCode 127 instead of opaque tool error.
	missingRes, err := svc.ExecuteJob(t.Context(), localconnector.ExecuteJobRequest{
		UserID: "user-legacy", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-legacy-2", SourceCallID: "call-legacy-2", DirectoryID: "ws-loop",
		Command: "missing-cmd", Args: []string{},
	})
	if err != nil || missingRes.ExitCode != 127 || !strings.Contains(missingRes.Stderr, "executable file not found") {
		t.Fatalf("legacy missing binary = (%+v, %v)", missingRes, err)
	}
}

func TestListWorkspaceJobsFilteringIsolationAndMutualExclusion(t *testing.T) {
	tier := localconnector.TierCompanion
	repo := localconnectortest.NewMemoryRepository()
	svc := localconnector.NewService(repo, localconnector.NewHub(), func(context.Context, string) (string, error) {
		return tier, nil
	})
	base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	localconnector.SetServiceNow(svc, func() time.Time { return base })

	if err := repo.CreatePairing(t.Context(), "u1", localconnector.HashSecret("code-1"), base.Add(time.Minute), base); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ConsumePairingAndUpsertBinding(t.Context(), localconnector.HashSecret("code-1"), localconnector.Binding{
		DeviceID: "dev-1", DeviceName: "Mac", TokenHash: localconnector.HashSecret("tok-1"),
	}, base); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveWorkspaces(t.Context(), "u1", 1, []localconnector.DispatchedDirectory{
		{ID: "dir-a", Path: "/Users/alice/A", Label: "A"},
		{ID: "dir-b", Path: "/Users/alice/B", Label: "B"},
	}); err != nil {
		t.Fatal(err)
	}

	// Unpaired user returns empty list without error when filtering by directoryId.
	unpaired, err := svc.ListWorkspaceJobs(t.Context(), "u-unpaired", localconnector.JobListFilter{DirectoryID: "dir-a"})
	if err != nil || len(unpaired.Jobs) != 0 {
		t.Fatalf("unpaired ListWorkspaceJobs = (%+v, %v)", unpaired, err)
	}

	if _, err := repo.CreateOrAttachJob(t.Context(), localconnector.Job{
		JobID: "job-1", UserID: "u1", WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1",
		DirectoryID: "dir-a", Command: "go", Args: []string{"version"}, ArgsSHA256: "sha-1", State: localconnector.JobStateRunning,
	}, base); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateOrAttachJob(t.Context(), localconnector.Job{
		JobID: "job-2", UserID: "u1", WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-2",
		DirectoryID: "dir-b", Command: "make", Args: []string{"build"}, ArgsSHA256: "sha-2", State: localconnector.JobStateSucceeded,
	}, base.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateOrAttachJob(t.Context(), localconnector.Job{
		JobID: "job-other", UserID: "u2", WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-1",
		DirectoryID: "dir-a", Command: "rm", Args: []string{}, ArgsSHA256: "sha-3", State: localconnector.JobStateRunning,
	}, base.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}

	allU1, err := svc.ListWorkspaceJobs(t.Context(), "u1", localconnector.JobListFilter{Limit: 10})
	if err != nil || len(allU1.Jobs) != 2 || allU1.Jobs[0].JobID != "job-2" || allU1.Jobs[1].JobID != "job-1" {
		t.Fatalf("allU1 = (%+v, %v)", allU1, err)
	}
	byTurn, err := svc.ListWorkspaceJobs(t.Context(), "u1", localconnector.JobListFilter{ConversationID: "conv-1", TurnID: "turn-1"})
	if err != nil || len(byTurn.Jobs) != 1 || byTurn.Jobs[0].JobID != "job-1" {
		t.Fatalf("byTurn = (%+v, %v)", byTurn, err)
	}
	if _, err := svc.ListWorkspaceJobs(t.Context(), "u1", localconnector.JobListFilter{DirectoryID: "dir-forbidden"}); !errors.Is(err, localconnector.ErrForbiddenDirectory) {
		t.Fatalf("expected ErrForbiddenDirectory, got %v", err)
	}

	tier = localconnector.TierWorkstation
	if _, err := svc.ListWorkspaceJobs(t.Context(), "u1", localconnector.JobListFilter{}); !errors.Is(err, localconnector.ErrWorkstationMutuallyExcl) {
		t.Fatalf("expected ErrWorkstationMutuallyExcl, got %v", err)
	}
}

func TestListWorkspaceJobsReconcilesStaleRunningJobsAndKeepsActiveOnes(t *testing.T) {
	dir := localconnector.DispatchedDirectory{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge", Label: "LoopForge"}
	svc, token := setupPairedServiceForJobs(t, "u-stale", []localconnector.DispatchedDirectory{dir})
	base := time.Date(2026, 11, 29, 20, 35, 0, 0, time.UTC)
	now := base.Add(2 * time.Minute)
	localconnector.SetServiceNow(svc, func() time.Time { return now })

	if _, err := localconnector.ServiceRepo(svc).CreateOrAttachJob(t.Context(), localconnector.Job{
		JobID: "job-zombie", UserID: "u-stale", WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-z",
		DirectoryID: "ws-loop", Command: "go", Args: []string{"version"}, ArgsSHA256: "sha-z", State: localconnector.JobStateRunning,
	}, base); err != nil {
		t.Fatal(err)
	}
	if _, err := localconnector.ServiceRepo(svc).CreateOrAttachJob(t.Context(), localconnector.Job{
		JobID: "job-alive", UserID: "u-stale", WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-a",
		DirectoryID: "ws-loop", Command: "go", Args: []string{"test"}, ArgsSHA256: "sha-a", State: localconnector.JobStateRunning,
	}, base.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := localconnector.ServiceRepo(svc).CreateOrAttachJob(t.Context(), localconnector.Job{
		JobID: "job-very-old", UserID: "u-stale", WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: "turn-o",
		DirectoryID: "ws-loop", Command: "make", Args: []string{"build"}, ArgsSHA256: "sha-o", State: localconnector.JobStateRunning,
	}, base.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// First check offline 24h+ expiration without disturbing newer job while offline.
	offlineList, err := svc.ListWorkspaceJobs(t.Context(), "u-stale", localconnector.JobListFilter{Limit: 10})
	if err != nil || len(offlineList.Jobs) != 3 {
		t.Fatalf("offline ListWorkspaceJobs = (%+v, %v)", offlineList, err)
	}
	byID := map[string]localconnector.WorkspaceJobEntry{}
	for _, item := range offlineList.Jobs {
		byID[item.JobID] = item
	}
	if byID["job-very-old"].State != localconnector.JobStateFailed || byID["job-zombie"].State != localconnector.JobStateRunning {
		t.Fatalf("unexpected offline states: %+v", byID)
	}

	// Bring device online: device reports job-zombie not found, job-alive still running.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeTunnel(w, r)
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/skybot/local-connector/tunnel"
	conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	doneServing := make(chan struct{})
	go func() {
		defer close(doneServing)
		for {
			var f localconnector.Frame
			if readErr := wsjson.Read(context.Background(), conn, &f); readErr != nil {
				return
			}
			if f.Type != "rpc_request" || f.Method != "job.poll" {
				continue
			}
			var in struct {
				JobID string `json:"jobId"`
			}
			_ = json.Unmarshal(f.Params, &in)
			if in.JobID == "job-zombie" {
				_ = wsjson.Write(context.Background(), conn, localconnector.Frame{
					Type:  "rpc_response",
					ID:    f.ID,
					Error: &localconnector.RPCError{Code: "not_found", Message: "not found"},
				})
				continue
			}
			res, _ := json.Marshal(localconnector.JobStatusPayload{
				JobID: "job-alive", WorkspaceID: "ws-loop", Command: "go", ArgsSHA256: "sha-a",
				State: localconnector.JobStateRunning, StdoutTail: "running ok\n",
			})
			_ = wsjson.Write(context.Background(), conn, localconnector.Frame{Type: "rpc_response", ID: f.ID, Result: res})
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !localconnector.ServiceHub(svc).IsOnline("u-stale") && time.Now().Before(deadline) {
		runtime.Gosched()
	}

	onlineList, err := svc.ListWorkspaceJobs(t.Context(), "u-stale", localconnector.JobListFilter{Limit: 10})
	if err != nil || len(onlineList.Jobs) != 3 {
		t.Fatalf("online ListWorkspaceJobs = (%+v, %v)", onlineList, err)
	}
	byID = map[string]localconnector.WorkspaceJobEntry{}
	for _, item := range onlineList.Jobs {
		byID[item.JobID] = item
	}
	if byID["job-zombie"].State != localconnector.JobStateFailed || byID["job-zombie"].ExitCode != -1 {
		t.Fatalf("expected job-zombie converged to failed, got %+v", byID["job-zombie"])
	}
	if byID["job-alive"].State != localconnector.JobStateRunning || byID["job-alive"].StdoutTail != "running ok\n" {
		t.Fatalf("expected job-alive refreshed and running, got %+v", byID["job-alive"])
	}
}

func TestExecuteJobStartErrorConvergesStaleRunningState(t *testing.T) {
	dir := localconnector.DispatchedDirectory{ID: "ws-loop", Path: "/Users/alice/Github/LoopForge", Label: "LoopForge"}
	svc, token := setupPairedServiceForJobs(t, "u-err", []localconnector.DispatchedDirectory{dir})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc.ServeTunnel(w, r)
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/connector/v1/tunnel"
	conn, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()

	go func() {
		for {
			var f localconnector.Frame
			if readErr := wsjson.Read(context.Background(), conn, &f); readErr != nil {
				return
			}
			if f.Type == "rpc_request" && f.Method == "job.start" {
				_ = wsjson.Write(context.Background(), conn, localconnector.Frame{
					Type:  "rpc_response",
					ID:    f.ID,
					Error: &localconnector.RPCError{Code: "invalid_request", Message: "bad workspace"},
				})
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !localconnector.ServiceHub(svc).IsOnline("u-err") && time.Now().Before(deadline) {
		runtime.Gosched()
	}

	_, execErr := svc.ExecuteJob(t.Context(), localconnector.ExecuteJobRequest{
		UserID: "u-err", WorkspaceID: "ws-cloud", ConversationID: "conv-1",
		TurnID: "turn-err", SourceCallID: "call-err", DirectoryID: "ws-loop",
		Command: "go", Args: []string{"version"},
	})
	if execErr == nil {
		t.Fatal("expected ExecuteJob error")
	}

	listed, err := svc.ListWorkspaceJobs(t.Context(), "u-err", localconnector.JobListFilter{Limit: 10})
	if err != nil || len(listed.Jobs) != 1 || listed.Jobs[0].State != localconnector.JobStateFailed {
		t.Fatalf("expected failed converged job without leaving running state, got (%+v, %v)", listed, err)
	}
}
