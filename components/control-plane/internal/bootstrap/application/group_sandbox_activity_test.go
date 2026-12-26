package application

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
)

type groupActivityProvider struct {
	sandbox.Provider
	handles         []sandbox.Handle
	status          sandbox.Status
	listErr, getErr error
	got             sandbox.Handle
}

func (p *groupActivityProvider) List(context.Context) ([]sandbox.Handle, error) {
	return p.handles, p.listErr
}
func (p *groupActivityProvider) Get(_ context.Context, handle sandbox.Handle) (sandbox.Status, error) {
	p.got = handle
	return p.status, p.getErr
}

func testGroupActivity(provider *groupActivityProvider) groupSandboxActivity {
	return groupSandboxActivity{provider: provider, load: func(context.Context, string) (group.Record, error) {
		return group.Record{GroupChatID: "group-a", EnvironmentID: "environment-a", Generation: 23}, nil
	}}
}

func TestGroupSandboxActivityUsesLifecycleGenerationAndMatchedHandle(t *testing.T) {
	t.Parallel()
	tokenKey := []byte("0123456789abcdef0123456789abcdef")
	wantBearer := "Bearer " + sandboxtoken.DeriveDaemonToken(tokenKey, "group", "environment-a", 23)
	for _, active := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/internal/v1/runtime-activity" || r.Header.Get("X-Fusion-Group-Id") != "group-a" || r.Header.Get("X-Forwarded-User") != "group-a" || r.Header.Get("X-Fusion-Runtime-Generation") != "23" || r.Header.Get("Authorization") != wantBearer {
				t.Errorf("wrong activity request: %s %s %v", r.Method, r.URL.Path, r.Header)
			}
			if _, err := fmt.Fprintf(w, `{"active":%t,"lastActivityAt":"2026-11-06T00:00:00Z"}`, active); err != nil {
				t.Errorf("write activity response: %v", err)
			}
		}))
		host, port, _ := net.SplitHostPort(server.Listener.Addr().String())
		number, _ := strconv.Atoi(port)
		provider := &groupActivityProvider{handles: []sandbox.Handle{{ID: "other", TaskID: "other-environment"}, {ID: "chosen", TaskID: "environment-a"}}, status: sandbox.Status{Ready: true, Phase: sandbox.PhaseRunning, PodIP: host, ObservedGeneration: 999}}
		activity := testGroupActivity(provider)
		activity.port = int32(number)
		activity.daemonTokenKey = tokenKey
		result, err := activity.ActiveExecutions(t.Context(), "group-a", "environment-a")
		server.Close()
		if err != nil || result != active || provider.got.ID != "chosen" {
			t.Fatalf("activity=%v error=%v handle=%+v", result, err, provider.got)
		}
	}
}

func TestGroupSandboxActivityFailsClosedForUnknownRuntime(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		provider groupActivityProvider
	}{
		{"list error", groupActivityProvider{listErr: errors.New("offline")}},
		{"missing", groupActivityProvider{}},
		{"duplicate", groupActivityProvider{handles: []sandbox.Handle{{TaskID: "environment-a"}, {TaskID: "environment-a"}}}},
		{"get error", groupActivityProvider{handles: []sandbox.Handle{{TaskID: "environment-a"}}, getErr: errors.New("offline")}},
		{"not ready", groupActivityProvider{handles: []sandbox.Handle{{TaskID: "environment-a"}}, status: sandbox.Status{Phase: sandbox.PhaseRunning, PodIP: "127.0.0.1"}}},
		{"unknown phase", groupActivityProvider{handles: []sandbox.Handle{{TaskID: "environment-a"}}, status: sandbox.Status{Ready: true, Phase: "unknown", PodIP: "127.0.0.1"}}},
		{"bad address", groupActivityProvider{handles: []sandbox.Handle{{TaskID: "environment-a"}}, status: sandbox.Status{Ready: true, Phase: sandbox.PhaseRunning, PodIP: "example.test"}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := testGroupActivity(&test.provider).ActiveExecutions(t.Context(), "group-a", "environment-a"); err == nil {
				t.Fatal("unknown observation allowed sleep")
			}
		})
	}
}

func TestGroupSandboxActivityRejectsInvalidIdentitySnapshot(t *testing.T) {
	t.Parallel()
	for _, record := range []group.Record{{}, {GroupChatID: "other", EnvironmentID: "environment-a", Generation: 1}, {GroupChatID: "group-a", EnvironmentID: "other", Generation: 1}, {GroupChatID: "group-a", EnvironmentID: "environment-a"}} {
		activity := testGroupActivity(&groupActivityProvider{})
		activity.load = func(context.Context, string) (group.Record, error) { return record, nil }
		if _, err := activity.ActiveExecutions(t.Context(), "group-a", "environment-a"); err == nil {
			t.Fatal("bad snapshot accepted")
		}
	}
	activity := testGroupActivity(&groupActivityProvider{})
	activity.load = func(context.Context, string) (group.Record, error) { return group.Record{}, errors.New("unavailable") }
	if _, err := activity.ActiveExecutions(t.Context(), "group-a", "environment-a"); err == nil {
		t.Fatal("load error ignored")
	}
}

func TestGroupSandboxActivityBodyAndHTTPFailures(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{}`, `{"active":false}`, `{"active":null,"lastActivityAt":"2026-11-06T00:00:00Z"}`, `{"active":"unknown"}`, `{"active":false,"lastActivityAt":"invalid"}`, `{"active":false,"lastActivityAt":"2026-11-06T00:00:00Z"}{}`, strings.Repeat("x", 4097)} {
		response := &http.Response{StatusCode: 200, Body: http.NoBody}
		response.Body = io.NopCloser(strings.NewReader(body))
		if _, err := decodeGroupSandboxActivity(response); err == nil {
			t.Fatalf("unknown response accepted: %s", body)
		}
	}
	if _, err := decodeGroupSandboxActivity(&http.Response{StatusCode: 503, Body: http.NoBody}); err == nil {
		t.Fatal("HTTP error ignored")
	}
}

func TestGroupSandboxActivityHonorsCancellationAndRefusesRedirect(t *testing.T) {
	t.Parallel()
	provider := &groupActivityProvider{handles: []sandbox.Handle{{TaskID: "environment-a"}}, status: sandbox.Status{Ready: true, Phase: sandbox.PhaseRunning, PodIP: "127.0.0.1"}}
	activity := testGroupActivity(provider)
	activity.client = &http.Client{Transport: groupActivityRoundTrip(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := activity.ActiveExecutions(ctx, "group-a", "environment-a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation: %v", err)
	}
	calls := 0
	activity.client = &http.Client{Transport: groupActivityRoundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"http://other.invalid/"}}, Body: http.NoBody}, nil
	})}
	if _, err := activity.ActiveExecutions(t.Context(), "group-a", "environment-a"); err == nil || calls != 1 {
		t.Fatalf("redirect followed: calls=%d err=%v", calls, err)
	}
}

func TestGroupSandboxActivityFailsClosedWhenResponseCloseFails(t *testing.T) {
	t.Parallel()
	provider := &groupActivityProvider{handles: []sandbox.Handle{{TaskID: "environment-a"}}, status: sandbox.Status{Ready: true, Phase: sandbox.PhaseRunning, PodIP: "127.0.0.1"}}
	activity := testGroupActivity(provider)
	closeErr := errors.New("close failed")
	body := &groupActivityResponseBody{Reader: strings.NewReader(`{"active":false,"lastActivityAt":"2026-11-06T00:00:00Z"}`), closeErr: closeErr}
	activity.client = &http.Client{Transport: groupActivityRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	})}
	if active, err := activity.ActiveExecutions(t.Context(), "group-a", "environment-a"); active || !errors.Is(err, closeErr) {
		t.Fatalf("failed close accepted: active=%v err=%v", active, err)
	}
	if !body.closed {
		t.Fatal("response body was not closed")
	}
}

type groupActivityResponseBody struct {
	io.Reader
	closeErr error
	closed   bool
}

func (b *groupActivityResponseBody) Close() error {
	b.closed = true
	return b.closeErr
}

type groupActivityRoundTrip func(*http.Request) (*http.Response, error)

func (f groupActivityRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
