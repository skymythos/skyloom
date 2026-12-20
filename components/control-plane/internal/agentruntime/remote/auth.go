package remote

import (
	"context"
	"crypto/subtle"
	"errors"
	"os"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/agentbot/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func LoadTokenFile(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("Agent Bot token file is required")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o007 != 0 || info.Size() < 32 || info.Size() > 4096 {
		return "", errors.New("Agent Bot token file is invalid")
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("read Agent Bot token file")
	}
	token := strings.TrimSpace(string(payload))
	if len(token) < 32 || len(token) > 4096 {
		return "", errors.New("Agent Bot token is invalid")
	}
	return token, nil
}

func ServerOptions(token string) ([]grpc.ServerOption, error) {
	token = strings.TrimSpace(token)
	if len(token) < 32 || len(token) > 4096 {
		return nil, ErrInvalidConfig
	}
	return []grpc.ServerOption{grpc.StreamInterceptor(func(server any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if info.FullMethod == agentbotv1.AgentBotService_Execute_FullMethodName && !authorized(stream.Context(), token) {
			return status.Error(codes.Unauthenticated, "agent bot authentication failed")
		}
		return handler(server, stream)
	})}, nil
}

func authorized(ctx context.Context, expected string) bool {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
		return false
	}
	actual := strings.TrimSpace(strings.TrimPrefix(values[0], "Bearer "))
	return len(actual) == len(expected) && subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}
