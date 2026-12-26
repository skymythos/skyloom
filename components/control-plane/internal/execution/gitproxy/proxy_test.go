package gitproxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGitProxyEnforcesReadOnlyAndInjectsAuthServerSide(t *testing.T) {
	t.Parallel()
	var seenAuth, seenPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenPath = r.URL.RequestURI()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	srv := httptest.NewServer(nil)
	defer srv.Close()

	proxy := New(Config{
		InternalBaseURL: srv.URL,
		HTTPTransport:   upstream.Client().Transport,
	})
	srv.Config.Handler = proxy

	roTok, roURL, err := proxy.MintLease(LeaseSpec{
		UpstreamRepoURL: upstream.URL + "/org/repo.git",
		AuthHeader:      "Bearer secret-pat",
		AllowPush:       false,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Revoke(roTok)

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, roURL+"/info/refs?service=git-upload-pack", nil)
	req.Header.Set("Authorization", "Bearer attacker-token")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || seenAuth != "Bearer secret-pat" || seenPath != "/org/repo.git/info/refs?service=git-upload-pack" {
		t.Fatalf("unexpected ro proxy result status=%d auth=%q path=%q", resp.StatusCode, seenAuth, seenPath)
	}

	pushResp, err := srv.Client().Post(roURL+"/git-receive-pack", "application/x-git-receive-pack-request", strings.NewReader("pkt"))
	if err != nil {
		t.Fatal(err)
	}
	_ = pushResp.Body.Close()
	if pushResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for push on read-only lease, got %d", pushResp.StatusCode)
	}

	rwTok, rwURL, err := proxy.MintLease(LeaseSpec{
		UpstreamRepoURL: upstream.URL + "/org/repo.git",
		AuthHeader:      "Bearer secret-pat",
		AllowPush:       true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pushOK, err := srv.Client().Post(rwURL+"/git-receive-pack", "application/x-git-receive-pack-request", strings.NewReader("pkt"))
	if err != nil {
		t.Fatal(err)
	}
	_ = pushOK.Body.Close()
	if pushOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for push on rw lease, got %d", pushOK.StatusCode)
	}
	proxy.Revoke(rwTok)

	afterRevoke, err := srv.Client().Get(rwURL + "/info/refs?service=git-upload-pack")
	if err != nil {
		t.Fatal(err)
	}
	_ = afterRevoke.Body.Close()
	if afterRevoke.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revoke, got %d", afterRevoke.StatusCode)
	}
}
