package consolestate

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
)

type wireEvent struct {
	ID      string
	Type    string
	Payload struct {
		EventID string `json:"eventId"`
		Payload struct {
			Topics   []string          `json:"topics"`
			Versions map[string]string `json:"versions"`
			Modes    map[string]string `json:"modes"`
		} `json:"payload"`
	}
}

func readEvent(t *testing.T, reader *bufio.Reader) wireEvent {
	t.Helper()
	var event wireEvent
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimSpace(line)
		if line == "" && event.Type != "" {
			return event
		}
		if value, ok := strings.CutPrefix(line, "id: "); ok {
			event.ID = value
		}
		if value, ok := strings.CutPrefix(line, "event: "); ok {
			event.Type = value
		}
		if value, ok := strings.CutPrefix(line, "data: "); ok {
			if err = json.Unmarshal([]byte(value), &event.Payload); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func fixtureSnapshot() notification.Snapshot {
	return notification.Snapshot{Epoch: "durable-epoch", ConfigEpoch: "configuration-1",
		Versions: map[string]string{"chat.projects": "2", "serverless.functions": "3"},
		Modes:    map[string]string{"chat.projects": "notification", "serverless.functions": "notification"}}
}

func principal() iam.Principal {
	return iam.Principal{SubjectID: "user-1", WorkspaceIDs: []string{"workspace-1"}}
}

func openStream(t *testing.T, config Config, checkpoint string) (*bufio.Reader, io.Closer) {
	t.Helper()
	handler := New(config)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(iam.WithPrincipal(r.Context(), principal())))
	}))
	t.Cleanup(server.Close)
	request, err := http.NewRequest(http.MethodGet, server.URL+"?workspaceId=workspace-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Last-Event-ID", checkpoint)
	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status: %d", response.StatusCode)
	}
	return bufio.NewReader(response.Body), response.Body
}

func streamConfig(snapshot notification.Snapshot, updates <-chan notification.Update) Config {
	return Config{Lifetime: time.Second, Subscribe: func(context.Context, notification.Scope) (notification.Snapshot, <-chan notification.Update, func(), error) {
		return snapshot, updates, func() {}, nil
	}, Revalidate: func(context.Context, *http.Request) (iam.Principal, bool) { return principal(), true }}
}

// 恢复游标记录完整失效向量，不能把一次跨topic更新的第二项提前ACK掉。
func TestResumeCarriesAllChangedTopicsInOneFrame(t *testing.T) {
	initial := fixtureSnapshot()
	updates := make(chan notification.Update, 1)
	reader, _ := openStream(t, streamConfig(initial, updates), "")
	ready := readEvent(t, reader)
	slices.Sort(ready.Payload.Payload.Topics)
	if ready.Type != "state.ready" || !reflect.DeepEqual(ready.Payload.Payload.Topics, []string{"chat.projects", "serverless.functions"}) {
		t.Fatalf("ready: %+v", ready)
	}
	next := fixtureSnapshot()
	next.Versions = map[string]string{"chat.projects": "4", "serverless.functions": "5"}
	updates <- notification.Update{Snapshot: next}
	changed := readEvent(t, reader)
	slices.Sort(changed.Payload.Payload.Topics)
	if changed.Type != "state.resync" || !reflect.DeepEqual(changed.Payload.Payload.Topics, ready.Payload.Payload.Topics) {
		t.Fatalf("changed: %+v", changed)
	}
	data, err := base64.RawURLEncoding.DecodeString(changed.ID)
	if err != nil {
		t.Fatal(err)
	}
	var cursor struct {
		V map[string]string `json:"v"`
	}
	if json.Unmarshal(data, &cursor) != nil || !reflect.DeepEqual(cursor.V, next.Versions) || changed.Payload.EventID != changed.ID {
		t.Fatalf("checkpoint did not cover both changes: %s", data)
	}
}

func TestUnchangedResumeDoesNotInvalidateQueries(t *testing.T) {
	initial := fixtureSnapshot()
	checkpoint := encodeCheckpoint(notification.Scope{UserID: "user-1", WorkspaceID: "workspace-1"}, initial)
	reader, _ := openStream(t, streamConfig(initial, make(chan notification.Update)), checkpoint)
	event := readEvent(t, reader)
	if len(event.Payload.Payload.Topics) != 0 || len(event.Payload.Payload.Modes) != 2 {
		t.Fatalf("unchanged reconnect: %+v", event)
	}
}

func TestScopeOrEpochMismatchForcesAuthorizedBaseline(t *testing.T) {
	for _, test := range []struct{ user, workspace, epoch string }{{"other", "workspace-1", "durable-epoch"}, {"user-1", "other", "durable-epoch"}, {"user-1", "workspace-1", "old-epoch"}} {
		initial := fixtureSnapshot()
		old := fixtureSnapshot()
		old.Epoch = test.epoch
		checkpoint := encodeCheckpoint(notification.Scope{UserID: test.user, WorkspaceID: test.workspace}, old)
		reader, _ := openStream(t, streamConfig(initial, make(chan notification.Update)), checkpoint)
		if len(readEvent(t, reader).Payload.Payload.Topics) != 2 {
			t.Fatalf("scope mismatch accepted: %+v", test)
		}
	}
}

func TestRevocationStopsStreamBeforeNextSnapshot(t *testing.T) {
	updates := make(chan notification.Update, 1)
	config := streamConfig(fixtureSnapshot(), updates)
	var revoked atomic.Bool
	config.Revalidate = func(context.Context, *http.Request) (iam.Principal, bool) { return principal(), !revoked.Load() }
	reader, _ := openStream(t, config, "")
	_ = readEvent(t, reader)
	revoked.Store(true)
	updates <- notification.Update{Snapshot: fixtureSnapshot()}
	if readEvent(t, reader).Type != "state.access-revoked" {
		t.Fatal("revocation not delivered")
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("stream continued after revocation: %v", err)
	}
}

func TestModeChangeWithoutVersionUpdate(t *testing.T) {
	updates := make(chan notification.Update, 1)
	reader, _ := openStream(t, streamConfig(fixtureSnapshot(), updates), "")
	_ = readEvent(t, reader)
	next := fixtureSnapshot()
	next.Modes["chat.projects"] = "legacy"
	updates <- notification.Update{Snapshot: next}
	event := readEvent(t, reader)
	if event.Type != "state.mode" || event.Payload.Payload.Modes["chat.projects"] != "legacy" || len(event.Payload.Payload.Topics) != 0 {
		t.Fatalf("mode change: %+v", event)
	}
}

func TestHeartbeatAndCancellationDoNotReadSnapshotsAgain(t *testing.T) {
	var calls atomic.Int32
	closed := make(chan struct{})
	var once sync.Once
	config := streamConfig(fixtureSnapshot(), make(chan notification.Update))
	config.Heartbeat = time.Millisecond
	config.Subscribe = func(context.Context, notification.Scope) (notification.Snapshot, <-chan notification.Update, func(), error) {
		calls.Add(1)
		return fixtureSnapshot(), make(chan notification.Update), func() { once.Do(func() { close(closed) }) }, nil
	}
	reader, response := openStream(t, config, "")
	_ = readEvent(t, reader)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ": keep-alive") || calls.Load() != 1 {
		t.Fatalf("heartbeat queried state: %q %v %d", line, err, calls.Load())
	}
	_ = response.Close()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("subscription not released")
	}
}

func TestInvalidQueriesAndCheckpointsAreRejected(t *testing.T) {
	for _, query := range []string{"", "?workspaceId=workspace-1&workspaceId=other", "?workspaceId=workspace-1&userId=other", "?workspaceId=bad/path"} {
		request := httptest.NewRequest(http.MethodGet, "/"+query, nil)
		request = request.WithContext(iam.WithPrincipal(request.Context(), principal()))
		response := httptest.NewRecorder()
		New(streamConfig(fixtureSnapshot(), nil)).ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("%q: %d", query, response.Code)
		}
	}
	for _, raw := range []string{"?", strings.Repeat("x", 8193), base64.RawURLEncoding.EncodeToString([]byte(`{"u":"u","w":"w","e":"e","v":{"a":"NaN"}}`))} {
		if _, err := decodeCheckpoint(raw); err == nil {
			t.Fatalf("checkpoint accepted: %q", raw[:1])
		}
	}
}

func TestHandshakeRejectsUntrustedIdentityAndUnavailableSources(t *testing.T) {
	unavailable := streamConfig(fixtureSnapshot(), nil)
	unavailable.Subscribe = func(context.Context, notification.Scope) (notification.Snapshot, <-chan notification.Update, func(), error) {
		return notification.Snapshot{}, nil, nil, errors.New("storage unavailable")
	}
	revoked := streamConfig(fixtureSnapshot(), nil)
	revoked.Revalidate = func(context.Context, *http.Request) (iam.Principal, bool) {
		return iam.Principal{}, false
	}
	for _, test := range []struct {
		name, method, cursor string
		config               Config
		principal            bool
		want                 int
	}{
		{"method", http.MethodPost, "", Config{}, true, 405},
		{"principal", http.MethodGet, "", unavailable, false, 403},
		{"cursor", http.MethodGet, "?", unavailable, true, 400},
		{"dependencies", http.MethodGet, "", Config{}, true, 503},
		{"storage", http.MethodGet, "", unavailable, true, 503},
		{"session", http.MethodGet, "", revoked, true, 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/?workspaceId=workspace-1", nil)
			request.Header.Set("Last-Event-ID", test.cursor)
			if test.principal {
				request = request.WithContext(iam.WithPrincipal(request.Context(), principal()))
			}
			response := httptest.NewRecorder()
			New(test.config).ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status=%d, want %d", response.Code, test.want)
			}
		})
	}
}

// 即使没有业务变化，session撤销也必须在心跳复验时关闭，不能等下一次通知。
func TestQuietStreamRevalidatesSessionOnHeartbeat(t *testing.T) {
	config := streamConfig(fixtureSnapshot(), make(chan notification.Update))
	config.Heartbeat = time.Millisecond
	var revoked atomic.Bool
	config.Revalidate = func(context.Context, *http.Request) (iam.Principal, bool) {
		return principal(), !revoked.Load()
	}
	reader, _ := openStream(t, config, "")
	_ = readEvent(t, reader)
	revoked.Store(true)
	if event := readEvent(t, reader); event.Type != "state.access-revoked" {
		t.Fatalf("quiet revoked stream kept alive: %+v", event)
	}
}

func TestStreamPushesAuthzResyncAndRevokesOnLoss(t *testing.T) {
	authzCh := make(chan AuthzNotice, 4)
	config := streamConfig(fixtureSnapshot(), make(chan notification.Update))
	config.SubscribeAuthz = func() (<-chan AuthzNotice, func()) {
		return authzCh, func() {}
	}
	var revoked atomic.Bool
	config.Revalidate = func(context.Context, *http.Request) (iam.Principal, bool) {
		return principal(), !revoked.Load()
	}
	reader, _ := openStream(t, config, "")
	_ = readEvent(t, reader)

	authzCh <- AuthzNotice{UserIDs: []string{"other-user"}, WorkspaceID: "workspace-1"}
	authzCh <- AuthzNotice{UserIDs: []string{principal().SubjectID}, WorkspaceID: "workspace-1"}
	event := readEvent(t, reader)
	if event.Type != "state.resync" || !reflect.DeepEqual(event.Payload.Payload.Topics, []string{"auth.permissions"}) {
		t.Fatalf("unexpected authz resync event: %+v", event)
	}

	revoked.Store(true)
	authzCh <- AuthzNotice{UserIDs: nil, WorkspaceID: ""}
	if revokedEvent := readEvent(t, reader); revokedEvent.Type != "state.access-revoked" {
		t.Fatalf("expected state.access-revoked after authz loss, got %+v", revokedEvent)
	}
}
