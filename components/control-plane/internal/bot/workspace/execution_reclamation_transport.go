package conversationworkspace

import (
	"context"
	"crypto/tls"
	"net/url"
	"strconv"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func callReclamationRuntime(ctx context.Context, access RuntimeAccess, binding RegisteredTurn, request api.Request) (api.Response, error) {
	target, err := url.Parse(access.BaseURL)
	if err != nil || !validReclamationEndpoint(target) {
		return api.Response{}, ErrUnavailable
	}
	security, err := reclamationTransportSecurity(target.Scheme)
	if err != nil {
		return api.Response{}, err
	}
	conn, err := grpc.NewClient(target.Host, grpc.WithTransportCredentials(security))
	if err != nil {
		return api.Response{}, ErrUnavailable
	}
	defer func() { _ = conn.Close() }()
	call, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	call = metadata.AppendToOutgoingContext(call, "x-fusion-user-id", binding.OwnerUserID, "x-fusion-runtime-generation", strconv.FormatUint(binding.Generation, 10))
	if access.BearerToken != "" {
		call = metadata.AppendToOutgoingContext(call, "authorization", "Bearer "+access.BearerToken)
	}
	response, err := api.Call(call, conn, request)
	if err != nil {
		return api.Response{}, ErrUnavailable
	}
	return response, nil
}

func validReclamationEndpoint(target *url.URL) bool {
	return target.Host != "" && target.User == nil && target.RawQuery == "" && target.Fragment == "" && (target.Path == "" || target.Path == "/")
}

func reclamationTransportSecurity(scheme string) (credentials.TransportCredentials, error) {
	switch scheme {
	case "http":
		return insecure.NewCredentials(), nil
	case "https":
		return credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12}), nil
	default:
		return nil, ErrUnavailable
	}
}
