package gateway

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// negotiationStatus 记录握手的 HTTP 事实，不依赖 SDK 的错误文本或 JSON-RPC 错误码。
// SDK 可能先 server/discover 再 initialize；任何成功 POST 或不确定失败都会禁止传输回退。
type negotiationStatus struct {
	mu               sync.Mutex
	statuses         []int
	failed, finished bool
}

func (s *negotiationStatus) record(response *http.Response, err error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished {
		return
	}
	if err != nil || response == nil {
		s.failed = true
		return
	}
	s.statuses = append(s.statuses, response.StatusCode)
}

func (s *negotiationStatus) finish() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = true
	if s.failed || len(s.statuses) == 0 {
		return false
	}
	for _, status := range s.statuses {
		if status != http.StatusBadRequest && status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
			return false
		}
	}
	return true
}

type remoteTransport struct {
	origin   *url.URL
	checkURL func(string) error
	base     http.RoundTripper
	headers  map[string]string
	query    map[string]string
	state    *negotiationStatus
	tracker  *remoteDiagnostics
}

func (t remoteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !sameOrigin(t.origin, request.URL) || t.checkURL(request.URL.String()) != nil {
		t.state.record(nil, ErrInvalid)
		return nil, ErrInvalid
	}
	// legacy endpoint 事件可改变 POST 路径；先限制 origin 和地址策略，再注入个人凭据。
	// 即使上游要求 Idempotency-Key，也不能让 net/http 在 EOF 后自动重放有副作用的 RPC。
	request = request.Clone(request.Context())
	request.GetBody = nil
	epoch := t.tracker.begin(request.Method == http.MethodPost)
	injectQuery(request.URL, t.query)
	response, err := (headerTransport{base: t.base, headers: t.headers}).RoundTrip(request)
	if request.Method == http.MethodPost {
		t.state.record(response, err)
	}
	t.tracker.observe(epoch, response, err)
	return response, err
}

// remoteDiagnostics 只记录安全类别和状态码，不影响 SDK 的 HTTP 响应处理。
type remoteDiagnostics struct {
	mu      sync.Mutex
	status  int
	issue   error
	epoch   uint64
	rpcCode int
	hasRPC  bool
}

func (d *remoteDiagnostics) reset() {
	d.begin(true)
}

func (d *remoteDiagnostics) begin(reset bool) uint64 {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if reset {
		d.epoch++
		d.status, d.issue = 0, nil
		d.rpcCode, d.hasRPC = 0, false
	}
	return d.epoch
}

func (d *remoteDiagnostics) observe(epoch uint64, response *http.Response, err error) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if epoch != d.epoch {
		return
	}
	if err != nil {
		d.issue = classifyUpstream(err)
	}
	if response == nil {
		return
	}
	if response.StatusCode >= 300 {
		d.status = response.StatusCode
	}
	if response.Body != nil {
		response.Body = &remoteDiagnosticBody{ReadCloser: response.Body, tracker: d, epoch: epoch, capture: response.StatusCode >= 300}
	}
}

func (d *remoteDiagnostics) failure(err error) error {
	if d == nil {
		return classifyUpstream(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hasRPC {
		return &upstreamDiagnostic{code: "upstream_protocol_error", status: d.status, rpcCode: d.rpcCode}
	}
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok && (rpc.Code != -32005 || (d.status == 0 && d.issue == nil)) {
		return &upstreamDiagnostic{code: "upstream_protocol_error", status: d.status, rpcCode: int(rpc.Code)}
	}
	if d.issue != nil {
		return d.issue
	}
	if d.status != 0 {
		return &upstreamDiagnostic{code: "upstream_http_error", status: d.status}
	}
	return classifyUpstream(err)
}

type remoteDiagnosticBody struct {
	io.ReadCloser
	tracker *remoteDiagnostics
	epoch   uint64
	capture bool
	buffer  bytes.Buffer
}

func (b *remoteDiagnosticBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.capture && n > 0 {
		_, _ = b.buffer.Write(p[:n])
	}
	if b.capture && errors.Is(err, io.EOF) {
		b.captureRPC()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		b.tracker.observe(b.epoch, nil, err)
	}
	return n, err
}

// 仅解析 SDK 已读取的错误响应；最终状态只保留协议数字码。
func (b *remoteDiagnosticBody) captureRPC() {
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

// injectQuery 在保留上游已有查询参数的前提下写入认证参数。
// 认证值最后写入，因此同名业务参数不能覆盖凭据；编码由 url.Values 完成。
func injectQuery(target *url.URL, query map[string]string) {
	if target == nil || len(query) == 0 {
		return
	}
	values := target.Query()
	for name, value := range query {
		values.Set(name, value)
	}
	target.RawQuery = values.Encode()
	target.ForceQuery = false
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && originPort(a) == originPort(b)
}

func originPort(address *url.URL) string {
	if port := address.Port(); port != "" {
		return port
	}
	if address.Scheme == "https" {
		return "443"
	}
	return "80"
}
