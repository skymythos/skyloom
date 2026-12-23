// Package response owns the HTTP Query/Command response envelope.
package response

import (
	"context"
	"errors"
	"net/http"

	"go.opentelemetry.io/otel/trace"
)

const successCode = "ok"

// Fault is a transport-safe failure already classified by a domain Adapter.
// Data must not contain untrusted error strings or secrets.
type Fault struct {
	Status int
	Code   string
	Info   string
	Data   any
}

type envelope struct {
	Code  string `json:"code"`
	Info  string `json:"info"`
	Data  any    `json:"data"`
	Total *int   `json:"total,omitempty"`
	// NextCursor 是下一页的游标，只有分页列表的非最后一页才有。
	NextCursor         string   `json:"nextCursor,omitempty"`
	UnavailableSources []string `json:"unavailableSources,omitempty"`
}

// OK writes a successful non-list response. Nil data is represented by {} so
// callers never need a special 204/no-body branch.
func OK(writer http.ResponseWriter, request *http.Request, data any) {
	Write(writer, request, http.StatusOK, data)
}

// Created writes a successful resource-creation response.
func Created(writer http.ResponseWriter, request *http.Request, data any) {
	Write(writer, request, http.StatusCreated, data)
}

// Accepted writes an accepted asynchronous command response.
func Accepted(writer http.ResponseWriter, request *http.Request, data any) {
	Write(writer, request, http.StatusAccepted, data)
}

// Write writes a successful non-list response with the given status.
func Write(writer http.ResponseWriter, request *http.Request, status int, data any) {
	writeHeaders(writer, request.Context())
	writer.WriteHeader(status)
	_ = jsonEncoder(writer, envelope{Code: successCode, Info: "", Data: nonNilData(data)})
}

// List writes a successful list response with the exact query total.
func List(writer http.ResponseWriter, request *http.Request, status int, data any, total int) {
	writeHeaders(writer, request.Context())
	writer.WriteHeader(status)
	_ = jsonEncoder(writer, envelope{Code: successCode, Info: "", Data: nonNilData(data), Total: &total})
}

// ListWithUnavailableSources 写出带部分不可用来源标记的列表响应。
func ListWithUnavailableSources(writer http.ResponseWriter, request *http.Request, status int, data any, total int, unavailableSources []string) {
	writeHeaders(writer, request.Context())
	writer.WriteHeader(status)
	_ = jsonEncoder(writer, envelope{Code: successCode, Info: "", Data: nonNilData(data), Total: &total, UnavailableSources: unavailableSources})
}

// ListPage writes one page of a cursor-paged list. total is the item count of
// this page; an empty nextCursor means the list has no more pages, and the
// envelope then matches List.
func ListPage(writer http.ResponseWriter, request *http.Request, status int, data any, total int, nextCursor string) {
	writeHeaders(writer, request.Context())
	writer.WriteHeader(status)
	_ = jsonEncoder(writer, envelope{Code: successCode, Info: "", Data: nonNilData(data), Total: &total, NextCursor: nextCursor})
}

// ErrorRule 定义哨兵错误到传输 Fault 的映射条目。
type ErrorRule struct {
	Targets     []error
	Fault       Fault
	DynamicInfo func(error) string
}

// Rule 为单个哨兵错误构造静态映射规则。
func Rule(target error, status int, code, info string) ErrorRule {
	return ErrorRule{Targets: []error{target}, Fault: Fault{Status: status, Code: code, Info: info}}
}

// MapError 按顺序匹配错误规则并返回对应的传输 Fault；未命中时返回 defaultFault。
func MapError(err error, defaultFault Fault, rules ...ErrorRule) Fault {
	for _, rule := range rules {
		for _, target := range rule.Targets {
			if target == nil || !errors.Is(err, target) {
				continue
			}
			fault := rule.Fault
			if rule.DynamicInfo != nil {
				fault.Info = rule.DynamicInfo(err)
			}
			return fault
		}
	}
	return defaultFault
}

// WriteMappedError 将领域错误按规则表映射并输出统一错误信封。
func WriteMappedError(writer http.ResponseWriter, request *http.Request, err error, defaultFault Fault, rules ...ErrorRule) {
	Failure(writer, request, MapError(err, defaultFault, rules...))
}

// Paginate 返回 1-based 分页区间切片；越界时返回非 nil 空切片。
func Paginate[T any](items []T, page, size int) []T {
	if page < 1 {
		page = 1
	}
	if size <= 0 {
		return []T{}
	}
	start := (page - 1) * size
	if start >= len(items) {
		return []T{}
	}
	end := min(start+size, len(items))
	return items[start:end]
}

// Failure writes a classified failure. The trace ID is sourced only from the
// server trace context and safely replaces any same-named caller field.
func Failure(writer http.ResponseWriter, request *http.Request, fault Fault) {
	status := fault.Status
	if status < http.StatusBadRequest || status > 599 {
		status = http.StatusInternalServerError
	}
	writeHeaders(writer, request.Context())
	writer.WriteHeader(status)
	_ = jsonEncoder(writer, envelope{Code: fault.Code, Info: fault.Info, Data: failureData(fault.Data, traceID(request.Context()))})
}

func nonNilData(data any) any {
	if data == nil {
		return map[string]any{}
	}
	return data
}

func failureData(data any, id string) any {
	if id == "" {
		return nonNilData(data)
	}
	values := map[string]any{"traceId": id}
	switch value := data.(type) {
	case nil:
		return values
	case map[string]any:
		for key, item := range value {
			if key != "traceId" {
				values[key] = item
			}
		}
		return values
	default:
		values["details"] = value
		return values
	}
}

func writeHeaders(writer http.ResponseWriter, ctx context.Context) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	if id := traceID(ctx); id != "" {
		writer.Header().Set("X-Trace-Id", id)
	}
}

func traceID(ctx context.Context) string {
	spanContext := trace.SpanContextFromContext(ctx)
	if !spanContext.HasTraceID() {
		return ""
	}
	return spanContext.TraceID().String()
}
