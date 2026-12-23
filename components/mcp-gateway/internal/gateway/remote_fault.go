package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// upstreamDiagnostic 只保留可安全暴露的类别与数字，不保存原始错误或响应。
type upstreamDiagnostic struct {
	code    string
	status  int
	rpcCode int
}

func (e *upstreamDiagnostic) Error() string { return e.code }
func (e *upstreamDiagnostic) Unwrap() error { return ErrUpstream }

func classifyUpstream(err error) error {
	if _, ok := errors.AsType[*upstreamDiagnostic](err); ok || errors.Is(err, ErrInvalid) {
		return err
	}
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return &upstreamDiagnostic{code: "upstream_protocol_error", rpcCode: int(rpc.Code)}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &upstreamDiagnostic{code: "upstream_timeout"}
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return &upstreamDiagnostic{code: "upstream_dns_error"}
	}
	if isRemoteTLSFailure(err) {
		return &upstreamDiagnostic{code: "upstream_tls_error"}
	}
	if network, ok := errors.AsType[net.Error](err); ok {
		if network.Timeout() {
			return &upstreamDiagnostic{code: "upstream_timeout"}
		}
		return &upstreamDiagnostic{code: "upstream_connection_failed"}
	}
	return &upstreamDiagnostic{code: "upstream_invalid_response"}
}

func isRemoteTLSFailure(err error) bool {
	var certificate *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	return errors.As(err, &certificate) || errors.As(err, &authority) || errors.As(err, &host) || errors.As(err, &invalid) || errors.As(err, &record) || errors.As(err, &alert)
}
