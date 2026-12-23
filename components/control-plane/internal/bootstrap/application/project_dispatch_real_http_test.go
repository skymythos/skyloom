package application

import (
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

// 仅发行会话使用隔离测试种子；每次HTTP请求都经过正式Cookie/PG/当前权限认证。
func serveProjectRealHTTP(t *testing.T, w *dispatchRunnerWire) {
	t.Helper()
	token := rand.Text()
	hash := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	err := w.runner.users.CreateSession(t.Context(), identity.Session{ID: uuid.NewString(), UserID: w.runner.owner.SubjectID, TokenHash: hash[:], CreatedAt: now, LastSeenAt: now, IdleExpires: now.Add(time.Hour), AbsoluteEnds: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	w.server = httptest.NewServer(identity.NewSessionAuthenticator(w.runner.identities).Middleware(w.runner.handler))
	assertProjectRealUnauthorized(t, w, "")
	assertProjectRealUnauthorized(t, w, rand.Text())
	endpoint, err := url.Parse(w.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	identity.SetBrowserSession(recorder, httptest.NewRequest(http.MethodGet, w.server.URL, nil), identity.LoginResult{Token: token, ExpiresAt: now.Add(time.Hour)})
	jar.SetCookies(endpoint, recorder.Result().Cookies())
	w.server.Client().Jar = jar
}

func TestProjectDispatchRealSnapshotClearsOmittedEvidence(t *testing.T) {
	t.Parallel()
	var second atomic.Bool
	w := &dispatchRunnerWire{t: t}
	w.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body := `{"data":{}}`
		if strings.Contains(request.URL.Path, "project-threads") {
			body = `{"data":[{"id":"thread","overview":{"latestDelivery":{"id":"snapshot","repositories":[{"name":"repo"}]}}}]}`
			if !second.Load() {
				body = `{"data":[{"id":"thread","overview":{"blocker":{"code":"missing"},"latestDelivery":{"id":"output","missingEvidence":["repository_snapshot"]}}}]}`
			}
		}
		_, _ = io.WriteString(writer, body)
	}))
	t.Cleanup(w.server.Close)
	evidence := &projectRealEvidence{}
	readProjectRealConversations(w, evidence)
	if len(evidence.Threads[0].Overview.LatestDelivery.MissingEvidence) != 1 {
		t.Fatal("initial incomplete delivery was not observed")
	}
	second.Store(true)
	readProjectRealConversations(w, evidence)
	overview := evidence.Threads[0].Overview
	if overview.Blocker != nil || len(overview.LatestDelivery.MissingEvidence) != 0 || len(overview.LatestDelivery.Repositories) != 1 {
		t.Fatal("new snapshot retained omitted fields from an obsolete delivery")
	}
}

func assertProjectRealUnauthorized(t *testing.T, w *dispatchRunnerWire, token string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, w.server.URL+"/api/v1/chat/projects?workspaceId=workspace", nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.AddCookie(&http.Cookie{Name: "fusion_session", Value: token})
	}
	response, err := w.server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid browser session accepted: HTTP %d", response.StatusCode)
	}
}
