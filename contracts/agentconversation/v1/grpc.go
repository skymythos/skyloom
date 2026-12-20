package agentconversationv1

import (
	"context"
	"encoding/json"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type Server interface {
	Call(context.Context, *Request) (*Response, error)
}

func Register(server *grpc.Server, implementation Server) {
	server.RegisterService(&grpc.ServiceDesc{ServiceName: ServiceName, HandlerType: (*Server)(nil), Methods: []grpc.MethodDesc{{MethodName: "Call", Handler: func(s any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
		value := new(wrapperspb.BytesValue)
		if err := decode(value); err != nil {
			return nil, err
		}
		handle := func(ctx context.Context, _ any) (any, error) {
			if len(value.Value) > MaxMessageBytes {
				return nil, status.Error(codes.ResourceExhausted, "request too large")
			}
			var request Request
			if json.Unmarshal(value.Value, &request) != nil {
				return nil, status.Error(codes.InvalidArgument, "invalid request")
			}
			response, err := s.(Server).Call(ctx, &request)
			if err != nil {
				return nil, err
			}
			data, err := json.Marshal(response)
			if err != nil {
				return nil, status.Error(codes.Internal, "response unavailable")
			}
			return wrapperspb.Bytes(data), nil
		}
		if interceptor == nil {
			return handle(ctx, value)
		}
		return interceptor(ctx, value, &grpc.UnaryServerInfo{Server: s, FullMethod: Method}, handle)
	}}}}, implementation)
}
func Call(ctx context.Context, client grpc.ClientConnInterface, request Request) (Response, error) {
	var out Response
	data, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	reply := new(wrapperspb.BytesValue)
	err = client.Invoke(ctx, Method, wrapperspb.Bytes(data), reply, grpc.MaxCallRecvMsgSize(MaxMessageBytes), grpc.MaxCallSendMsgSize(MaxMessageBytes))
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(reply.Value, &out)
	return out, err
}
