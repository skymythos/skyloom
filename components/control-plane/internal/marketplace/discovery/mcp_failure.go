package discovery

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// discoveryFailure 不保留上游响应或错误文本，兼容既有 ErrDiscovery 判断。
func discoveryFailure(code string, status, rpcCode int) error {
	return errors.Join(ErrDiscovery, &mcpgateway.Failure{Code: code, UpstreamStatus: status, RPCCode: rpcCode})
}

// discoveryTransport 观察 HTTP 事实，不改变原客户端、请求或响应行为。
type discoveryTransport struct {
	base       http.RoundTripper
	mu         sync.Mutex
	diagnostic error
	epoch      uint64
	rpcCode    int
	hasRPC     bool
}

func (t *discoveryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	epoch := t.begin(request.Method == http.MethodPost)
	response, err := t.base.RoundTrip(request)
	var diagnostic error
	if err != nil {
		diagnostic = classifyDiscoveryFailure(err)
	}
	if response != nil && response.StatusCode >= 300 {
		diagnostic = discoveryFailure("upstream_http_error", response.StatusCode, 0)
	}
	if response != nil && response.Body != nil {
		response.Body = &discoveryBody{ReadCloser: response.Body, tracker: t, epoch: epoch, capture: response.StatusCode >= 300}
	}
	if diagnostic != nil {
		t.record(epoch, diagnostic)
	}
	return response, err
}

func (t *discoveryTransport) record(epoch uint64, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if epoch != t.epoch {
		return
	}
	t.diagnostic = err
}

type discoveryBody struct {
	io.ReadCloser
	tracker *discoveryTransport
	epoch   uint64
	capture bool
	buffer  bytes.Buffer
}

func (b *discoveryBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.capture && n > 0 {
		if b.buffer.Len()+n > 2<<20 {
			b.capture = false
			b.buffer.Reset()
		} else {
			_, _ = b.buffer.Write(p[:n])
		}
	}
	if b.capture && errors.Is(err, io.EOF) {
		b.captureRPC()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		b.tracker.record(b.epoch, classifyDiscoveryFailure(err))
	}
	return n, err
}

// 从 SDK 已读取的响应中只保留协议数字码。
func (b *discoveryBody) captureRPC() {
	message, err := jsonrpc.DecodeMessage(b.buffer.Bytes())
	b.buffer.Reset()
	response, ok := message.(*jsonrpc.Response)
	if err != nil || !ok || response.Error == nil {
		return
	}
	rpc, ok := errors.AsType[*jsonrpc.Error](response.Error)
	if !ok {
		return
	}
	b.tracker.mu.Lock()
	defer b.tracker.mu.Unlock()
	if b.epoch == b.tracker.epoch {
		b.tracker.rpcCode, b.tracker.hasRPC = int(rpc.Code), true
	}
}

func (t *discoveryTransport) reset() {
	t.begin(true)
}

func (t *discoveryTransport) begin(reset bool) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if reset {
		t.epoch++
		t.diagnostic = nil
		t.rpcCode, t.hasRPC = 0, false
	}
	return t.epoch
}

func (t *discoveryTransport) failure(err error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	var status int
	if prior, ok := errors.AsType[*mcpgateway.Failure](t.diagnostic); ok {
		status = prior.UpstreamStatus
	}
	if t.hasRPC {
		return discoveryFailure("upstream_protocol_error", status, t.rpcCode)
	}
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok && (rpc.Code != -32005 || t.diagnostic == nil) {
		return discoveryFailure("upstream_protocol_error", status, int(rpc.Code))
	}
	if t.diagnostic != nil {
		return t.diagnostic
	}
	return classifyDiscoveryFailure(err)
}

func classifyDiscoveryFailure(err error) error {
	if failure, ok := errors.AsType[*mcpgateway.Failure](err); ok {
		return discoveryFailure(failure.Code, failure.UpstreamStatus, failure.RPCCode)
	}
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return discoveryFailure("upstream_protocol_error", 0, int(rpc.Code))
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return discoveryFailure("upstream_timeout", 0, 0)
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return discoveryFailure("upstream_dns_error", 0, 0)
	}
	if isTLSFailure(err) {
		return discoveryFailure("upstream_tls_error", 0, 0)
	}
	if network, ok := errors.AsType[net.Error](err); ok {
		if network.Timeout() {
			return discoveryFailure("upstream_timeout", 0, 0)
		}
		return discoveryFailure("upstream_connection_failed", 0, 0)
	}
	return discoveryFailure("upstream_invalid_response", 0, 0)
}

func isTLSFailure(err error) bool {
	var certificate *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	return errors.As(err, &certificate) || errors.As(err, &authority) || errors.As(err, &host) || errors.As(err, &invalid) || errors.As(err, &record) || errors.As(err, &alert)
}
