// Package operation binds the OpenAPI operationId to runtime telemetry.
package operation

import (
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type parameterizedOperation struct {
	method, id string
	segments   []string
}

var parameterizedOperations = collectParameterizedOperations()

func collectParameterizedOperations() []parameterizedOperation {
	var result []parameterizedOperation
	for route, id := range operationIDs {
		method, path, _ := strings.Cut(route, " ")
		if strings.Contains(path, "{") {
			result = append(result, parameterizedOperation{method: method, id: id, segments: strings.Split(path, "/")})
		}
	}
	return result
}

// Lookup returns the stable OpenAPI operationId, including single-segment path parameters.
func Lookup(method, path string) string {
	if id := operationIDs[method+" "+path]; id != "" {
		return id
	}
	segments := strings.Split(path, "/")
	for _, operation := range parameterizedOperations {
		if operation.method == method && matchesOperationPath(operation.segments, segments) {
			return operation.id
		}
	}
	return ""
}

func matchesOperationPath(pattern, path []string) bool {
	if len(pattern) != len(path) {
		return false
	}
	for index, segment := range pattern {
		if len(segment) > 2 && strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			if path[index] == "" {
				return false
			}
			continue
		}
		if segment != path[index] {
			return false
		}
	}
	return true
}

// SpanName returns a stable span name and falls back for non-OpenAPI protocol routes.
func SpanName(_ string, r *http.Request) string {
	if operationID := Lookup(r.Method, r.URL.Path); operationID != "" {
		return operationID
	}
	return r.Method + " " + r.URL.Path
}

// Middleware exposes operationId to callers and enriches the active server span.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if operationID := Lookup(r.Method, r.URL.Path); operationID != "" {
			w.Header().Set("X-Operation-ID", operationID)
			span := trace.SpanFromContext(r.Context())
			span.SetAttributes(attribute.String("fusion.operation_id", operationID))
		}
		next.ServeHTTP(w, r)
	})
}
