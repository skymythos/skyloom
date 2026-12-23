package transport

import pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"

func rpcFrame(value *packet) *pb.Rpc {
	frame := &pb.Rpc{}
	switch {
	case value.request != nil:
		frame.Body = &pb.Rpc_Request{Request: value.request}
	case value.response != nil:
		frame.Body = &pb.Rpc_Response{Response: value.response}
	case value.cancel != nil:
		frame.Body = &pb.Rpc_Cancel{Cancel: value.cancel}
	}
	return frame
}
func rpcPacket(frame *pb.Rpc) *packet {
	return &packet{request: frame.GetRequest(), response: frame.GetResponse(), cancel: frame.GetCancel()}
}

func serverSend(stream pb.IMTransportService_ConnectServer) func(*packet) error {
	return func(value *packet) error {
		return stream.Send(&pb.ConnectResponse{Body: &pb.ConnectResponse_Rpc{Rpc: rpcFrame(value)}})
	}
}
func serverReceive(stream pb.IMTransportService_ConnectServer) func() (*packet, error) {
	return func() (*packet, error) {
		frame, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		return rpcPacket(frame.GetRpc()), nil
	}
}
func clientSend(stream pb.IMTransportService_ConnectClient) func(*packet) error {
	return func(value *packet) error {
		return stream.Send(&pb.ConnectRequest{Body: &pb.ConnectRequest_Rpc{Rpc: rpcFrame(value)}})
	}
}
func clientReceive(stream pb.IMTransportService_ConnectClient) func() (*packet, error) {
	return func() (*packet, error) {
		frame, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		return rpcPacket(frame.GetRpc()), nil
	}
}
