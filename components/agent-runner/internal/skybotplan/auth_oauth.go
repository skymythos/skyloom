package skybotplan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

func (a *Authorization) postForm(ctx context.Context, endpoint string, values url.Values, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("ChatGPT request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return tokenError("request", resp.StatusCode)
	}
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result); err != nil {
		return errors.New("ChatGPT response is invalid")
	}
	return nil
}

func newHostID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	s := hex.EncodeToString(value)
	return "urn:uuid:" + s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:], nil
}

type authAttempt struct {
	clientID string
	state    string
	nonce    string
	verifier string
	callback string
}

func (a *Authorization) prepareAttempt(record authorizationRecord, callback string) (authAttempt, string, error) {
	state, err := randomValue()
	if err != nil {
		return authAttempt{}, "", err
	}
	nonce, err := randomValue()
	if err != nil {
		return authAttempt{}, "", err
	}
	verifier, err := randomValue()
	if err != nil {
		return authAttempt{}, "", err
	}
	clientID := record.ClientID
	query := url.Values{"response_type": {"code"}, "redirect_uri": {callback}, "scope": {"openid profile email offline_access resource.invoke " + planScope},
		"resource": {planResource}, "state": {state}, "nonce": {nonce}, "ext_agent_host_id": {record.HostID}, "code_challenge_method": {"S256"}}
	if clientID == "" {
		clientID = "dynamic_agent_client"
		query.Set("agent_name_hint", applicationName)
	}
	query.Set("client_id", clientID)
	hash := sha256.Sum256([]byte(verifier))
	query.Set("code_challenge", base64.RawURLEncoding.EncodeToString(hash[:]))
	return authAttempt{clientID, state, nonce, verifier, callback}, issuer + "/api/accounts/authorize?" + query.Encode(), nil
}

func callbackClientID(attempt authAttempt, values url.Values) (string, error) {
	if values.Get("error") != "" {
		return "", errors.New("ChatGPT authorization was declined")
	}
	clientID := values.Get("client_id")
	if attempt.clientID != "dynamic_agent_client" {
		if clientID != "" && clientID != attempt.clientID {
			return "", errors.New("ChatGPT client registration mismatch")
		}
		clientID = attempt.clientID
	}
	if !strings.HasPrefix(clientID, "oaiapp_") || values.Get("code") == "" {
		return "", errors.New("ChatGPT authorization callback is incomplete")
	}
	return clientID, nil
}

func (a *Authorization) finishAttempt(ctx context.Context, attempt authAttempt, record authorizationRecord, values url.Values) error {
	clientID, err := callbackClientID(attempt, values)
	if err != nil {
		return err
	}
	var tokens tokenResponse
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {values.Get("code")},
		"code_verifier": {attempt.verifier}, "redirect_uri": {attempt.callback}, "resource": {planResource}}
	if err := a.postForm(ctx, issuer+"/api/accounts/oauth/token", form, &tokens); err != nil {
		return err
	}
	subject, err := a.verifyIDToken(ctx, tokens.IDToken, clientID, attempt.nonce)
	if err != nil {
		return err
	}
	if record.Subject != "" && record.Subject != subject {
		return errors.New("ChatGPT account does not match the existing connection; use a separate state directory for another account")
	}
	if !validTokens(tokens) || !hasScope(tokens.Scope, planScope) {
		return errors.New("ChatGPT subscription permission was not granted")
	}
	record.ClientID, record.Subject = clientID, subject
	record.AccessToken, record.RefreshToken = tokens.AccessToken, tokens.RefreshToken
	record.ExpiresAt, record.Scope = time.Now().Add(time.Duration(tokens.ExpiresIn)*time.Second), tokens.Scope
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.writeContext(ctx, record)
}

func validTokens(tokens tokenResponse) bool {
	return tokens.AccessToken != "" && tokens.RefreshToken != "" && strings.EqualFold(tokens.TokenType, "bearer") && tokens.ExpiresIn > 0 && tokens.ExpiresIn < 86400*31
}

// Connect 通过本机回调完成一次授权；onURL 接收交由用户浏览器打开的地址。
func (a *Authorization) Connect(ctx context.Context, onURL func(string) error) error {
	if onURL == nil {
		return errors.New("authorization URL handler is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	lock, err := a.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock(lock)
	record, err := a.read()
	if err != nil {
		return err
	}
	if record.HostID == "" {
		record.HostID, err = newHostID()
		if err != nil {
			return err
		}
		if err := a.writeContext(ctx, record); err != nil {
			return err
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	callback := fmt.Sprintf("http://127.0.0.1:%d/auth/callback", listener.Addr().(*net.TCPAddr).Port)
	attempt, authorizeURL, err := a.prepareAttempt(record, callback)
	if err != nil {
		return err
	}
	return a.awaitCallback(ctx, listener, attempt, authorizeURL, record, onURL)
}

type callbackSession struct {
	authorization *Authorization
	listener      net.Listener
	attempt       authAttempt
	record        authorizationRecord
	results       chan error
	used          atomic.Bool
	gate          sync.Mutex
	handlers      sync.WaitGroup
	stopped       bool
}

func (c *callbackSession) handle(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	c.gate.Lock()
	if c.stopped {
		c.gate.Unlock()
		http.Error(w, "授权已结束", http.StatusGone)
		return
	}
	c.handlers.Add(1)
	c.gate.Unlock()
	defer c.handlers.Done()
	if r.Method != http.MethodGet || r.Host != c.listener.Addr().String() || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(c.attempt.state)) != 1 || !c.used.CompareAndSwap(false, true) {
		http.Error(w, "授权回调无效", http.StatusBadRequest)
		return
	}
	err := c.authorization.finishAttempt(ctx, c.attempt, c.record, r.URL.Query())
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if err != nil {
		http.Error(w, "授权未完成，请返回 SkyBot 查看结果。", http.StatusBadRequest)
	} else {
		_, _ = io.WriteString(w, "SkyBot 已完成 ChatGPT 订阅授权，可以关闭此页面。")
	}
	c.results <- err
}

func (c *callbackSession) stop(ctx context.Context, server *http.Server, graceful bool) {
	c.gate.Lock()
	c.stopped = true
	c.gate.Unlock()
	if graceful {
		_ = server.Shutdown(context.WithoutCancel(ctx))
	} else {
		_ = server.Close()
	}
	c.handlers.Wait()
}

func (a *Authorization) awaitCallback(ctx context.Context, listener net.Listener, attempt authAttempt, authorizeURL string, record authorizationRecord, onURL func(string) error) error {
	session := &callbackSession{authorization: a, listener: listener, attempt: attempt, record: record, results: make(chan error, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) { session.handle(ctx, w, r) })
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		err := server.Serve(listener)
		if err == nil || errors.Is(err, http.ErrServerClosed) {
			return
		}
		select {
		case session.results <- errors.New("local authorization listener failed"):
		default:
		}
	}()
	if err := onURL(authorizeURL); err != nil {
		session.stop(ctx, server, false)
		return err
	}
	return session.wait(ctx, server)
}

func (c *callbackSession) wait(ctx context.Context, server *http.Server) error {
	select {
	case err := <-c.results:
		c.stop(ctx, server, true)
		return err
	case <-ctx.Done():
		c.stop(ctx, server, false)
		select {
		case err := <-c.results:
			if err == nil {
				return nil
			}
		default:
		}
		return ctx.Err()
	}
}

// AccessToken 获取有效令牌，并在到期前串行刷新。
func (a *Authorization) AccessToken(ctx context.Context) (string, error) {
	lock, err := a.lock(ctx)
	if err != nil {
		return "", err
	}
	defer unlock(lock)
	return a.accessTokenLocked(ctx)
}

// WithAccess 在持有连接租用期间执行调用，断开操作会等待该调用结束。
func (a *Authorization) WithAccess(ctx context.Context, action func(string) error) error {
	if action == nil {
		return errors.New("authorization action is required")
	}
	lock, err := a.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock(lock)
	token, err := a.accessTokenLocked(ctx)
	if err != nil {
		return err
	}
	return action(token)
}

func (a *Authorization) accessTokenLocked(ctx context.Context) (string, error) {
	record, err := a.read()
	if err != nil {
		return "", err
	}
	if !connected(record) {
		return "", errNotConnected
	}
	if time.Until(record.ExpiresAt) > time.Minute {
		return record.AccessToken, nil
	}
	var tokens tokenResponse
	values := url.Values{"grant_type": {"refresh_token"}, "client_id": {record.ClientID}, "refresh_token": {record.RefreshToken}, "resource": {planResource}}
	if err := a.postForm(ctx, issuer+"/api/accounts/oauth/token", values, &tokens); err != nil {
		return "", err
	}
	if !validTokens(tokens) || (tokens.Scope != "" && !hasScope(tokens.Scope, planScope)) {
		return "", errors.New("ChatGPT refresh response is incomplete")
	}
	record.AccessToken, record.RefreshToken = tokens.AccessToken, tokens.RefreshToken
	record.ExpiresAt = time.Now().Add(time.Duration(tokens.ExpiresIn) * time.Second)
	if tokens.Scope != "" {
		record.Scope = tokens.Scope
	}
	if err := a.writeContext(context.WithoutCancel(ctx), record); err != nil {
		return "", err
	}
	return record.AccessToken, nil
}

// Disconnect 停止本机使用并尝试撤销远端可续期会话。
func (a *Authorization) Disconnect(ctx context.Context) error {
	lock, err := a.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock(lock)
	record, err := a.read()
	if err != nil {
		return err
	}
	if record.RefreshToken == "" {
		return nil
	}
	revokeErr := a.revoke(ctx, record)
	record.AccessToken, record.RefreshToken, record.Scope = "", "", ""
	record.ExpiresAt = time.Time{}
	if err := a.writeContext(context.WithoutCancel(ctx), record); err != nil {
		return fmt.Errorf("clear local authorization: %w", err)
	}
	if revokeErr != nil {
		return errors.New("local authorization cleared; remote revocation was not confirmed")
	}
	return nil
}

func (a *Authorization) revoke(ctx context.Context, record authorizationRecord) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("ChatGPT discovery request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	var discovery struct {
		RevocationEndpoint string `json:"revocation_endpoint"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&discovery) != nil {
		return errors.New("ChatGPT discovery response is invalid")
	}
	endpoint, err := revocationURL(discovery.RevocationEndpoint)
	if err != nil {
		return err
	}
	values := url.Values{"client_id": {record.ClientID}, "token_type_hint": {"refresh_token"}, "token": {record.RefreshToken}}
	return a.postForm(ctx, endpoint, values, nil)
}

func revocationURL(value string) (string, error) {
	endpoint, err := url.Parse(value)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host != "auth.openai.com" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return "", errors.New("ChatGPT revocation endpoint is invalid")
	}
	return endpoint.String(), nil
}
