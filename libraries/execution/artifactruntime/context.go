package artifactruntime

import (
	"context"
	"strings"
)

type (
	payloadContextKey    struct{}
	employeeIDContextKey struct{}
)

func WithPayload(ctx context.Context, payload Payload) context.Context {
	return context.WithValue(ctx, payloadContextKey{}, payload)
}

func PayloadFromContext(ctx context.Context) (Payload, bool) {
	payload, ok := ctx.Value(payloadContextKey{}).(Payload)
	return payload, ok
}

func WithEmployeeID(ctx context.Context, employeeID string) context.Context {
	trimmed := strings.TrimSpace(employeeID)
	if ctx == nil || trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, employeeIDContextKey{}, trimmed)
}

func EmployeeIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	value, _ := ctx.Value(employeeIDContextKey{}).(string)
	return strings.TrimSpace(value)
}
