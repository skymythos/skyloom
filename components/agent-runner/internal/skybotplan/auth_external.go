package skybotplan

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ExternalAttempt holds PKCE and state material for a browser-based sign-in
// completed asynchronously via a returned loopback callback URL.
type ExternalAttempt struct {
	inner    authAttempt
	expected *url.URL
}

// ErrExternalCallbackMismatch indicates the pasted callback URL does not match
// the pending authorization attempt.
var ErrExternalCallbackMismatch = errors.New("ChatGPT callback does not match the pending authorization")

// SetTransport overrides outbound OAuth and Responses transport for tests.
func (a *Authorization) SetTransport(rt http.RoundTripper) {
	a.customTransport = rt
	a.client.Transport = rt
}

// StreamClient returns a proxy-disabled HTTP client for upstream model calls.
func (a *Authorization) StreamClient() *http.Client {
	client := upstreamClient()
	if a != nil && a.customTransport != nil {
		client.Transport = a.customTransport
	}
	return client
}

// BeginExternal prepares an OAuth authorization URL for an external browser
// while keeping PKCE and nonce material inside the Sandbox.
func (a *Authorization) BeginExternal(ctx context.Context, callbackURL string) (ExternalAttempt, string, error) {
	parsedCallback, err := url.Parse(callbackURL)
	if err != nil || parsedCallback.Scheme != "http" || parsedCallback.Host == "" {
		return ExternalAttempt{}, "", errors.New("invalid ChatGPT callback URL")
	}
	lock, err := a.lock(ctx)
	if err != nil {
		return ExternalAttempt{}, "", err
	}
	defer unlock(lock)
	record, err := a.read()
	if err != nil {
		return ExternalAttempt{}, "", err
	}
	if record.HostID == "" {
		record.HostID, err = newHostID()
		if err != nil {
			return ExternalAttempt{}, "", err
		}
		if err := a.writeContext(ctx, record); err != nil {
			return ExternalAttempt{}, "", err
		}
	}
	attempt, authorizeURL, err := a.prepareAttempt(record, callbackURL)
	if err != nil {
		return ExternalAttempt{}, "", err
	}
	return ExternalAttempt{inner: attempt, expected: parsedCallback}, authorizeURL, nil
}

// CompleteExternal verifies callback binding and exchanges the authorization
// code for tokens stored in the private Sandbox directory.
func (a *Authorization) CompleteExternal(ctx context.Context, attempt ExternalAttempt, callback *url.URL) error {
	if callback == nil || attempt.expected == nil ||
		!strings.EqualFold(callback.Scheme, attempt.expected.Scheme) ||
		callback.Host != attempt.expected.Host || callback.Path != attempt.expected.Path {
		return ErrExternalCallbackMismatch
	}
	query := callback.Query()
	if len(query["state"]) != 1 || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(attempt.inner.state)) != 1 {
		return ErrExternalCallbackMismatch
	}
	lock, err := a.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock(lock)
	record, err := a.read()
	if err != nil {
		return err
	}
	return a.finishAttempt(ctx, attempt.inner, record, query)
}

// AccountSubject returns the connected ChatGPT subject identifier when authorized.
func (a *Authorization) AccountSubject() (string, bool, error) {
	record, err := a.read()
	if err != nil || !connected(record) {
		return "", false, err
	}
	return record.Subject, true, nil
}

func upstreamClient() *http.Client {
	transport := &http.Transport{
		// 不把订阅凭据交给环境中任意配置的代理。
		ResponseHeaderTimeout: 50 * time.Second,
		IdleConnTimeout:       10 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		DisableKeepAlives:     true,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
