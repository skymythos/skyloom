package platformmcp

import (
	"context"
	"errors"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var ErrTransportClosed = errors.New("platform MCP transport is closed")

// ChannelTransport carries standard MCP JSON-RPC messages over an existing
// authenticated bidirectional application stream. It does not invent another
// RPC protocol; bytes are encoded and decoded by the official MCP SDK.
type ChannelTransport struct {
	incoming chan []byte
	send     func(context.Context, []byte) error
	done     chan struct{}
	once     sync.Once
	connect  sync.Once
	conn     *channelConnection
}

func NewChannelTransport(send func(context.Context, []byte) error) (*ChannelTransport, error) {
	if send == nil {
		return nil, ErrInvalidSession
	}
	transport := &ChannelTransport{incoming: make(chan []byte, 32), send: send, done: make(chan struct{})}
	transport.conn = &channelConnection{transport: transport}
	return transport, nil
}

func (transport *ChannelTransport) Connect(context.Context) (mcp.Connection, error) {
	connected := false
	transport.connect.Do(func() { connected = true })
	if !connected {
		return nil, ErrInvalidSession
	}
	return transport.conn, nil
}

func (transport *ChannelTransport) Deliver(ctx context.Context, data []byte) error {
	if transport == nil || len(data) == 0 {
		return ErrTransportClosed
	}
	message := append([]byte(nil), data...)
	select {
	case transport.incoming <- message:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-transport.done:
		return ErrTransportClosed
	}
}

func (transport *ChannelTransport) Close() error {
	if transport != nil {
		transport.once.Do(func() { close(transport.done) })
	}
	return nil
}

type channelConnection struct{ transport *ChannelTransport }

func (connection *channelConnection) Read(ctx context.Context) (jsonrpc.Message, error) {
	if connection == nil || connection.transport == nil {
		return nil, ErrTransportClosed
	}
	select {
	case data := <-connection.transport.incoming:
		return jsonrpc.DecodeMessage(data)
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-connection.transport.done:
		return nil, ErrTransportClosed
	}
}

func (connection *channelConnection) Write(ctx context.Context, message jsonrpc.Message) error {
	if connection == nil || connection.transport == nil {
		return ErrTransportClosed
	}
	data, err := jsonrpc.EncodeMessage(message)
	if err != nil {
		return err
	}
	return connection.transport.send(ctx, data)
}

func (connection *channelConnection) Close() error {
	if connection == nil || connection.transport == nil {
		return nil
	}
	return connection.transport.Close()
}

func (*channelConnection) SessionID() string { return "" }
