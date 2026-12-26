package development

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sandboxsecrets"
	"github.com/SkyMythos-ai/fusion-harness/libraries/security/sandboxtoken"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func loadDaemonToken() (string, error) {
	raw, _ := sandboxsecrets.LookupEnv(sandboxtoken.DaemonTokenEnv)
	token := strings.TrimSpace(raw)
	if len(token) < 32 {
		return "", errors.New("FUSION_SANDBOX_DAEMON_TOKEN must be at least 32 characters")
	}
	return token, nil
}

func bearerMatches(authHeader, expected string) bool {
	if expected == "" {
		return false
	}
	got, ok := strings.CutPrefix(strings.TrimSpace(authHeader), "Bearer ")
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(expected)) == 1
}

func requireDaemonBearer(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if !bearerMatches(r.Header.Get("Authorization"), token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func unaryDaemonAuthInterceptor(token string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		vals := md.Get("authorization")
		if len(vals) != 1 || !bearerMatches(vals[0], token) {
			return nil, status.Error(codes.Unauthenticated, "daemon bearer token required")
		}
		return handler(ctx, req)
	}
}

func streamDaemonAuthInterceptor(token string) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		md, _ := metadata.FromIncomingContext(ss.Context())
		vals := md.Get("authorization")
		if len(vals) != 1 || !bearerMatches(vals[0], token) {
			return status.Error(codes.Unauthenticated, "daemon bearer token required")
		}
		return handler(srv, ss)
	}
}
