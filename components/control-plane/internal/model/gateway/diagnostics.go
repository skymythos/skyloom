package llmgateway

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"go.opentelemetry.io/otel/trace"
)

const maxDiagnosticBodyBytes = 4 << 10

var safeDiagnosticTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,128}$`)

type upstreamDiagnostic struct {
	Operation       string
	GatewayID       string
	SourceGatewayID string
	ModelID         string
	Endpoint        string
	Reason          string
	Status          int
	RequestID       string
	Body            []byte
}

func (r *Registry) gatewayLogger() *slog.Logger {
	if r != nil && r.logger != nil {
		return r.logger
	}
	return slog.Default()
}

func (r *Registry) checkUpstreamResponse(ctx context.Context, response *http.Response, err error, diag upstreamDiagnostic, unauthorizedErr, failedErr error) error {
	if err != nil {
		diag.Reason = "request_failed"
		r.logUpstreamFailure(ctx, diag)
		return failedErr
	}
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		diag.Reason = "upstream_rejected"
		diag.Status = response.StatusCode
		diag.RequestID = safeUpstreamRequestID(response.Header)
		diag.Body = readUpstreamBodySample(response.Body)
		r.logUpstreamFailure(ctx, diag)
		return unauthorizedErr
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		diag.Reason = "upstream_rejected"
		diag.Status = response.StatusCode
		diag.RequestID = safeUpstreamRequestID(response.Header)
		diag.Body = readUpstreamBodySample(response.Body)
		r.logUpstreamFailure(ctx, diag)
		return failedErr
	}
	return nil
}

func (r *Registry) logUpstreamFailure(ctx context.Context, diag upstreamDiagnostic) {
	attrs := []any{"operation", diag.Operation, "reason", diag.Reason}
	if traceID := traceIDFromContext(ctx); traceID != "" {
		attrs = append(attrs, "trace_id", traceID)
	}
	attrs = appendNonEmptyAttr(attrs, "gateway_id", diag.GatewayID)
	attrs = appendNonEmptyAttr(attrs, "source_gateway_id", diag.SourceGatewayID)
	attrs = appendNonEmptyAttr(attrs, "model_id", diag.ModelID)
	attrs = appendNonEmptyAttr(attrs, "endpoint", safeEndpointForLog(diag.Endpoint))
	if diag.Status > 0 {
		attrs = append(attrs, "upstream_status", diag.Status)
	}
	attrs = appendNonEmptyAttr(attrs, "upstream_request_id", diag.RequestID)
	errType, errCode, errParam := extractSafeUpstreamError(diag.Body)
	attrs = appendNonEmptyAttr(attrs, "upstream_error_type", errType)
	attrs = appendNonEmptyAttr(attrs, "upstream_error_code", errCode)
	attrs = appendNonEmptyAttr(attrs, "upstream_error_param", errParam)
	r.gatewayLogger().Warn("gateway upstream request failed", attrs...)
}

func appendNonEmptyAttr(attrs []any, key, value string) []any {
	if value == "" {
		return attrs
	}
	return append(attrs, key, value)
}

func traceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	spanCtx := trace.SpanFromContext(ctx).SpanContext()
	if !spanCtx.IsValid() {
		return ""
	}
	return spanCtx.TraceID().String()
}

func safeEndpointForLog(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func readUpstreamBodySample(body io.Reader) []byte {
	if body == nil {
		return nil
	}
	data, _ := io.ReadAll(io.LimitReader(body, maxDiagnosticBodyBytes))
	return data
}

func safeUpstreamRequestID(headers http.Header) string {
	for _, key := range []string{"X-Request-Id", "Request-Id", "X-Dashscope-Request-Id"} {
		if value := safeDiagnosticToken(headers.Get(key)); value != "" {
			return value
		}
	}
	return ""
}

func extractSafeUpstreamError(data []byte) (string, string, string) {
	if len(data) == 0 {
		return "", "", ""
	}
	var envelope struct {
		Type  string `json:"type"`
		Code  string `json:"code"`
		Error struct {
			Type  string `json:"type"`
			Code  string `json:"code"`
			Param string `json:"param"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		return "", "", ""
	}
	errType := safeDiagnosticToken(envelope.Error.Type)
	if errType == "" {
		errType = safeDiagnosticToken(envelope.Type)
	}
	errCode := safeDiagnosticToken(envelope.Error.Code)
	if errCode == "" {
		errCode = safeDiagnosticToken(envelope.Code)
	}
	return errType, errCode, safeDiagnosticToken(envelope.Error.Param)
}

func safeDiagnosticToken(value string) string {
	trimmed := strings.TrimSpace(value)
	if !safeDiagnosticTokenPattern.MatchString(trimmed) {
		return ""
	}
	return trimmed
}
