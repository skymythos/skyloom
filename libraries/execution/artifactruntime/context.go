package artifactruntime

import "context"

type payloadContextKey struct{}

func WithPayload(ctx context.Context, payload Payload) context.Context {
	return context.WithValue(ctx, payloadContextKey{}, payload)
}

func PayloadFromContext(ctx context.Context) (Payload, bool) {
	payload, ok := ctx.Value(payloadContextKey{}).(Payload)
	return payload, ok
}
