package skybotplan

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func jsonResponse(status int, value any) *http.Response {
	body, _ := json.Marshal(value)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header)}
}

func signIDToken(t *testing.T, key *rsa.PrivateKey, clientID, nonce string) string {
	t.Helper()
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "test-key"})
	claims, _ := json.Marshal(map[string]any{"iss": issuer, "sub": "subject", "aud": clientID, "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix()})
	encode := base64.RawURLEncoding.EncodeToString
	signed := encode(header) + "." + encode(claims)
	hash := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + encode(sig)
}

func TestConnectValidatesAndPersistsAuthorization(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := NewAuthorization(dir)
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var nonce, callback string
	a.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/accounts/oauth/token":
			if err := req.ParseForm(); err != nil {
				t.Error(err)
			}
			if req.Form.Get("client_id") != "oaiapp_test" || req.Form.Get("redirect_uri") != callback || req.Form.Get("code_verifier") == "" {
				t.Error("exchange did not preserve the callback and PKCE binding")
			}
			return jsonResponse(200, map[string]any{"access_token": "access", "refresh_token": "refresh", "id_token": signIDToken(t, key, "oaiapp_test", nonce), "scope": "openid " + planScope, "token_type": "Bearer", "expires_in": 3600}), nil
		case "/.well-known/jwks.json":
			e := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1})
			n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
			return jsonResponse(200, map[string]any{"keys": []any{map[string]any{"kid": "test-key", "kty": "RSA", "use": "sig", "n": n, "e": e}}}), nil
		default:
			t.Errorf("unexpected request path %s", req.URL.Path)
			return jsonResponse(404, nil), nil
		}
	})
	err = a.Connect(context.Background(), func(address string) error {
		parsed, err := url.Parse(address)
		if err != nil {
			return err
		}
		q := parsed.Query()
		if q.Get("client_id") != "dynamic_agent_client" || q.Get("agent_name_hint") != applicationName || q.Get("code_challenge_method") != "S256" {
			return fmt.Errorf("invalid authorization parameters")
		}
		nonce, callback = q.Get("nonce"), q.Get("redirect_uri")
		bad, err := http.Get(callback + "?state=wrong&code=bad")
		if err != nil {
			return err
		}
		_ = bad.Body.Close()
		if bad.StatusCode != 400 {
			return fmt.Errorf("bad state accepted")
		}
		good := callback + "?" + (url.Values{"state": {q.Get("state")}, "client_id": {"oaiapp_test"}, "code": {"code"}}).Encode()
		reply, err := http.Get(good)
		if err != nil {
			return err
		}
		body, readErr := io.ReadAll(reply.Body)
		_ = reply.Body.Close()
		if readErr != nil || !strings.Contains(string(body), "SkyBot 已完成") {
			return fmt.Errorf("success response was not delivered")
		}
		if reply.StatusCode != 200 {
			return fmt.Errorf("valid callback rejected")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	status, err := a.Status()
	if err != nil || !status.Connected {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	token, err := a.AccessToken(context.Background())
	if err != nil || token != "access" {
		t.Fatalf("access token = %q, err = %v", token, err)
	}
	info, err := os.Stat(filepath.Join(dir, "authorization.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("record permissions: %v %v", info, err)
	}
	record, err := a.read()
	if err != nil || !strings.HasPrefix(record.HostID, "urn:uuid:") {
		t.Fatalf("record host: %v", err)
	}
}

func TestStatusDuringLeaseAndNonRegularCredentialFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "auth")
	a, err := NewAuthorization(dir)
	if err != nil {
		t.Fatal(err)
	}
	if transport, ok := a.client.Transport.(*http.Transport); !ok || transport.Proxy != nil {
		t.Fatal("authorization transport uses a proxy")
	}
	lock, err := a.lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock(lock)
	done := make(chan error, 1)
	go func() { _, err := a.Status(); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("status blocked on authorization lock")
	}
	if err := unix.Mkfifo(filepath.Join(dir, "authorization.json"), 0600); err != nil {
		t.Fatal(err)
	}
	go func() { _, err := a.Status(); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO accepted as credentials")
		}
	case <-time.After(time.Second):
		t.Fatal("status blocked on FIFO")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.lock(ctx); err == nil {
		t.Fatal("canceled context acquired authorization lock")
	}
}

func TestCanceledWritePreservesExistingConnection(t *testing.T) {
	a, err := NewAuthorization(filepath.Join(t.TempDir(), "auth"))
	if err != nil {
		t.Fatal(err)
	}
	old := authorizationRecord{HostID: "existing-host"}
	if err := a.writeContext(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.writeContext(ctx, authorizationRecord{HostID: "new-host"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("write error = %v", err)
	}
	record, err := a.read()
	if err != nil || record.HostID != old.HostID {
		t.Fatalf("canceled write replaced the existing record: %+v, %v", record, err)
	}
}

func TestCanceledCallbackWaitsForHandlerAndDoesNotCommit(t *testing.T) {
	a, err := NewAuthorization(filepath.Join(t.TempDir(), "auth"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var nonce string
	started, release := make(chan struct{}), make(chan struct{})
	a.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/accounts/oauth/token" {
			close(started)
			<-release
			return jsonResponse(200, map[string]any{"access_token": "access", "refresh_token": "refresh", "id_token": signIDToken(t, key, "oaiapp_test", nonce), "scope": planScope, "token_type": "Bearer", "expires_in": 3600}), nil
		}
		return jsonResponse(200, map[string]any{"keys": []any{map[string]any{"kid": "test-key", "kty": "RSA", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1})}}}), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	callbackURL := make(chan string, 1)
	finished := make(chan error, 1)
	go func() {
		finished <- a.Connect(ctx, func(address string) error {
			parsed, err := url.Parse(address)
			if err != nil {
				return err
			}
			q := parsed.Query()
			nonce = q.Get("nonce")
			callbackURL <- q.Get("redirect_uri") + "?" + (url.Values{"state": {q.Get("state")}, "client_id": {"oaiapp_test"}, "code": {"code"}}).Encode()
			return nil
		})
	}()
	address := <-callbackURL
	go func() {
		response, err := http.Get(address)
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	<-started
	cancel()
	select {
	case <-finished:
		t.Fatal("Connect released its lock while callback was active")
	case <-time.After(75 * time.Millisecond):
	}
	close(release)
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled connection result = %v", err)
	}
	status, err := a.Status()
	if err != nil || status.Connected {
		t.Fatalf("late callback committed after cancellation: %+v, %v", status, err)
	}
}

func TestConcurrentRefreshAndDisconnect(t *testing.T) {
	a, err := NewAuthorization(filepath.Join(t.TempDir(), "auth"))
	if err != nil {
		t.Fatal(err)
	}
	record := authorizationRecord{HostID: "urn:uuid:host", ClientID: "oaiapp_test", Subject: "subject", AccessToken: "expired", RefreshToken: "old", Scope: planScope, ExpiresAt: time.Now().Add(-time.Minute)}
	if err := a.writeContext(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	var refreshes atomic.Int32
	a.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/accounts/oauth/token":
			refreshes.Add(1)
			if err := req.ParseForm(); err != nil {
				t.Error(err)
			}
			if req.Form.Get("refresh_token") != "old" {
				t.Error("refresh token mismatch")
			}
			return jsonResponse(200, map[string]any{"access_token": "new", "refresh_token": "rotated", "token_type": "Bearer", "expires_in": 3600}), nil
		case "/.well-known/openid-configuration":
			return jsonResponse(200, map[string]any{"revocation_endpoint": issuer + "/revoke"}), nil
		case "/revoke":
			if err := req.ParseForm(); err != nil {
				t.Error(err)
			}
			if req.Form.Get("token") != "rotated" {
				t.Error("did not revoke rotated credential")
			}
			return jsonResponse(200, nil), nil
		default:
			return jsonResponse(404, nil), nil
		}
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			token, err := a.AccessToken(context.Background())
			if err != nil || token != "new" {
				t.Errorf("refresh = %q, %v", token, err)
			}
		})
	}
	wg.Wait()
	if refreshes.Load() != 1 {
		t.Fatalf("refreshes = %d", refreshes.Load())
	}
	if err := a.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	status, err := a.Status()
	if err != nil || status.Connected {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	if _, err := a.AccessToken(context.Background()); err == nil {
		t.Fatal("disconnected access succeeded")
	}
	stored, err := a.read()
	if err != nil || stored.RefreshToken != "" || stored.AccessToken != "" || stored.ClientID != record.ClientID {
		t.Fatal("disconnect did not clear credentials and preserve registration")
	}
}

func TestDisconnectReportsUnconfirmedRemoteRevocation(t *testing.T) {
	a, err := NewAuthorization(filepath.Join(t.TempDir(), "auth"))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.writeContext(t.Context(), authorizationRecord{ClientID: "oaiapp_test", Subject: "subject", AccessToken: "access", RefreshToken: "refresh", Scope: planScope}); err != nil {
		t.Fatal(err)
	}
	a.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) { return nil, fmt.Errorf("offline") })
	if err := a.Disconnect(context.Background()); err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("disconnect error = %v", err)
	}
	status, err := a.Status()
	if err != nil || status.Connected {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestPrivateDirectoryAndLockCancellation(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewAuthorization(dir); err == nil {
		t.Fatal("accepted non-private directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := NewAuthorization(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := a.lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock(lock)
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
	defer cancel()
	if _, err := a.AccessToken(ctx); err == nil {
		t.Fatal("lock did not honor cancellation")
	}
}

func TestIdentityVerificationRejectsTamperingAndWrongNonce(t *testing.T) {
	a, err := NewAuthorization(filepath.Join(t.TempDir(), "auth"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	a.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, map[string]any{"keys": []any{map[string]any{
			"kid": "test-key", "kty": "RSA", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1}),
		}}}), nil
	})
	token := signIDToken(t, key, "oaiapp_test", "expected")
	if _, err := a.verifyIDToken(context.Background(), token, "oaiapp_test", "wrong"); err == nil {
		t.Fatal("wrong nonce accepted")
	}
	if _, err := a.verifyIDToken(context.Background(), token, "oaiapp_other", "expected"); err == nil {
		t.Fatal("wrong audience accepted")
	}
	parts := strings.Split(token, ".")
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"tampered"}`))
	if _, err := a.verifyIDToken(context.Background(), strings.Join(parts, "."), "oaiapp_test", "expected"); err == nil {
		t.Fatal("tampered token accepted")
	}
}

func TestDisconnectWaitsForActiveAuthorizationLease(t *testing.T) {
	a, err := NewAuthorization(filepath.Join(t.TempDir(), "auth"))
	if err != nil {
		t.Fatal(err)
	}
	record := authorizationRecord{
		ClientID: "oaiapp_test", Subject: "subject", AccessToken: "access", RefreshToken: "refresh",
		Scope: planScope, ExpiresAt: time.Now().Add(time.Hour),
	}
	if err := a.writeContext(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	a.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/.well-known/openid-configuration" {
			return jsonResponse(200, map[string]any{"revocation_endpoint": issuer + "/revoke"}), nil
		}
		return jsonResponse(200, nil), nil
	})
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- a.WithAccess(context.Background(), func(token string) error {
			close(started)
			<-release
			if token != "access" {
				return fmt.Errorf("unexpected leased token")
			}
			return nil
		})
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
	defer cancel()
	if err := a.Disconnect(ctx); err == nil {
		t.Fatal("disconnect did not wait for active lease")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := a.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
}
