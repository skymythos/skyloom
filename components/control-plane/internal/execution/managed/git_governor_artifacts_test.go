package managed_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func TestGitGovernorRestoreListAndPresignedUpload(t *testing.T) {
	prevThreshold := managed.LargeArtifactThresholdBytes
	managed.LargeArtifactThresholdBytes = 8
	defer func() { managed.LargeArtifactThresholdBytes = prevThreshold }()

	var mu sync.Mutex
	s3Objects := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			s3Objects[key] = body
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			mu.Lock()
			data, ok := s3Objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			data, ok := s3Objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Srv.Close()

	sink, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint: s3Srv.URL, Bucket: "b", AccessKeyID: "ak", SecretAccessKey: "sk", UsePathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewS3BlobSink: %v", err)
	}
	if err := sink.PutSegment(t.Context(), "runs/ws/run/bundle.git", []byte("BUNDLE-BYTES")); err != nil {
		t.Fatalf("PutSegment bundle: %v", err)
	}

	var gitOps []string
	var stagedBundle []byte
	largeFile := []byte("0123456789ABCDEF")
	envdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			mr, _ := r.MultipartReader()
			p, _ := mr.NextPart()
			stagedBundle, _ = io.ReadAll(p)
			w.WriteHeader(http.StatusOK)
		case "/process.Process/Start":
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			var req e2bclient.StartProcessRequest
			if n > 5 {
				_ = json.Unmarshal(buf[5:n], &req)
			}
			w.Header().Set("Content-Type", "application/connect+json")
			w.WriteHeader(http.StatusOK)
			stdout := ""
			script := strings.Join(req.Process.Args, " ")
			switch {
			case req.Process.Cmd == "git":
				gitOps = append(gitOps, strings.Join(req.Process.Args, " "))
			case strings.Contains(script, "find"):
				stdout = "README.md\t12\tf\nsrc\t4096\td\n"
			case strings.Contains(script, "wc -c"):
				stdout = strconv.Itoa(len(largeFile)) + "\n"
			case strings.Contains(script, "sha256sum"):
				stdout = fmt.Sprintf("%x  -\n", sha256.Sum256(largeFile))
			case strings.Contains(script, "curl"):
				putURL := req.Process.Envs["FUSION_PRESIGNED_URL"]
				putReq, _ := http.NewRequestWithContext(r.Context(), http.MethodPut, putURL, bytes.NewReader(largeFile))
				putReq.ContentLength = int64(len(largeFile))
				putResp, _ := http.DefaultClient.Do(putReq)
				if putResp != nil {
					_ = putResp.Body.Close()
				}
			}
			if stdout != "" {
				writeShimFrame(t, w, map[string]any{"data": map[string]any{"stdout": []byte(stdout)}})
			}
			writeShimFrame(t, w, map[string]any{"end": map[string]any{"exitCode": 0, "exited": true}})
		}
	}))
	defer envdSrv.Close()

	client, _ := e2bclient.NewClient(e2bclient.Config{APIURL: envdSrv.URL})
	gov := managed.NewGitGovernor(client, e2bclient.EnvdTarget{DirectURL: envdSrv.URL}, sink)

	if err := gov.RestoreBundle(t.Context(), "/workspace/repo", "runs/ws/run/bundle.git"); err != nil {
		t.Fatalf("RestoreBundle: %v", err)
	}
	if string(stagedBundle) != "BUNDLE-BYTES" || len(gitOps) != 2 {
		t.Fatalf("unexpected bundle restore staged=%q gitOps=%v", string(stagedBundle), gitOps)
	}
	files, err := gov.ListWorkspaceFiles(t.Context(), "/workspace/repo")
	if err != nil || len(files) != 2 || files[0].Path != "README.md" || !files[1].Directory {
		t.Fatalf("ListWorkspaceFiles = %#v err=%v", files, err)
	}
	refs, err := gov.UploadLargeOutputsPresigned(t.Context(), "/workspace/repo", "ws", "run", "n1", []string{"dist/app.bin"})
	if err != nil || len(refs) != 1 || refs[0].SizeBytes != int64(len(largeFile)) || refs[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(largeFile)) {
		t.Fatalf("UploadLargeOutputsPresigned = %#v err=%v", refs, err)
	}

	limitErr := errors.New("too large")
	r := managed.NewLimitErrorReader(strings.NewReader("123456"), 5, limitErr)
	if _, err := io.ReadAll(r); !errors.Is(err, limitErr) {
		t.Fatalf("expected limitErr when reader exceeds bound, got %v", err)
	}
	okReader := managed.NewLimitErrorReader(strings.NewReader("12345"), 5, limitErr)
	gotOK, err := io.ReadAll(okReader)
	if err != nil || string(gotOK) != "12345" {
		t.Fatalf("exact-limit read = %q err=%v", string(gotOK), err)
	}
}
