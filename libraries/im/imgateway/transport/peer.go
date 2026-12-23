package transport

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/imtransport/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type packet struct {
	request  *pb.Request
	response *pb.Response
	cancel   *pb.Cancel
}
type dispatch func(context.Context, pb.Operation, []byte) (any, error)

// peer 的接收循环只分派，永不等待业务回调。发送与在途调用各有固定上限；
// 单个调用取消只撤销远端工作上下文，不能撤销已提交的业务或供应商副作用。
type peer struct {
	ctx         context.Context
	cancel      context.CancelFunc
	interrupt   func()
	send        func(*packet) error
	receive     func() (*packet, error)
	handle      dispatch
	outgoing    chan *packet
	next        atomic.Uint64
	mu          sync.Mutex
	pending     map[uint64]chan *pb.Response
	active      map[uint64]context.CancelFunc
	lastRequest uint64
	workers     sync.WaitGroup
	writerDone  chan struct{}
	readerDone  chan struct{}
}

func newPeer(ctx context.Context, interrupt func(), send func(*packet) error, receive func() (*packet, error), handle dispatch) *peer {
	ctx, cancel := context.WithCancel(ctx)
	return &peer{ctx: ctx, cancel: cancel, interrupt: interrupt, send: send, receive: receive, handle: handle,
		outgoing: make(chan *packet, maxInflight*2), pending: make(map[uint64]chan *pb.Response), active: make(map[uint64]context.CancelFunc), writerDone: make(chan struct{}), readerDone: make(chan struct{})}
}

func (p *peer) start(ctx context.Context) { go p.write(); go p.read(ctx) }

func (p *peer) stop() {
	p.cancel()
	p.mu.Lock()
	for _, cancel := range p.active {
		cancel()
	}
	p.mu.Unlock()
	if p.interrupt != nil {
		p.interrupt()
	}
}

func (p *peer) enqueue(ctx context.Context, value *packet) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.ctx.Done():
		return imgateway.ErrUnavailable
	case p.outgoing <- value:
		return nil
	}
}

func (p *peer) write() {
	defer close(p.writerDone)
	defer p.stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case value := <-p.outgoing:
			if err := p.send(value); err != nil {
				return
			}
		}
	}
}

func (p *peer) read(ctx context.Context) {
	defer close(p.readerDone)
	defer p.stop()
	for {
		value, err := p.receive()
		if err != nil {
			return
		}
		if err = p.accept(ctx, value); err != nil {
			return
		}
	}
}

func (p *peer) accept(ctx context.Context, value *packet) error {
	switch {
	case value.request != nil:
		return p.begin(ctx, value.request)
	case value.response != nil:
		response := value.response
		if response.Id == 0 || len(response.ProjectionJson) > maxProjectionBytes {
			return imgateway.ErrInvalid
		}
		p.mu.Lock()
		result := p.pending[response.Id]
		p.mu.Unlock()
		if result == nil {
			return nil
		}
		select {
		case result <- response:
		default:
			return imgateway.ErrInvalid
		}
	case value.cancel != nil:
		p.mu.Lock()
		cancel := p.active[value.cancel.Id]
		p.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	default:
		return imgateway.ErrInvalid
	}
	return nil
}

func (p *peer) begin(ctx context.Context, request *pb.Request) error {
	if request.Id == 0 || len(request.ProjectionJson) > maxProjectionBytes {
		return imgateway.ErrInvalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return imgateway.ErrUnavailable
	}
	if request.Id <= p.lastRequest {
		return imgateway.ErrInvalid
	}
	p.lastRequest = request.Id
	if len(p.active) >= maxInflight {
		// 接收线程不能在队列拥堵时等待，否则会阻塞已受理调用所需的响应。
		select {
		case p.outgoing <- &packet{response: &pb.Response{Id: request.Id, Error: wireError(imgateway.ErrUnavailable)}}:
			return nil
		default:
			return imgateway.ErrUnavailable
		}
	}
	ctx, cancel := requestContext(ctx, request)
	p.active[request.Id] = cancel
	p.workers.Add(1)
	go p.execute(ctx, cancel, request)
	return nil
}

func requestContext(ctx context.Context, request *pb.Request) (context.Context, context.CancelFunc) {
	if request.DeadlineUnixNano > 0 {
		return context.WithDeadline(ctx, time.Unix(0, request.DeadlineUnixNano))
	}
	if request.Operation == pb.Operation_OPERATION_START {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, callbackTimeout)
}

func (p *peer) execute(ctx context.Context, cancel context.CancelFunc, request *pb.Request) {
	defer p.workers.Done()
	defer cancel()
	defer func() { p.mu.Lock(); delete(p.active, request.Id); p.mu.Unlock() }()
	var result any
	err := ctx.Err()
	if err == nil {
		result, err = p.handle(ctx, request.Operation, request.ProjectionJson)
	}
	var data []byte
	if err == nil {
		data, err = encode(result)
	}
	// 错误响应必须能越过本次请求的取消，但不能越过会话关闭或无限等待。
	replyCtx, release := context.WithTimeout(context.WithoutCancel(ctx), callbackTimeout)
	defer release()
	if sendErr := p.enqueue(replyCtx, &packet{response: &pb.Response{Id: request.Id, ProjectionJson: data, Error: wireError(err)}}); sendErr != nil {
		p.stop()
	}
}

func (p *peer) call(ctx context.Context, op pb.Operation, input, output any) error {
	if op != pb.Operation_OPERATION_START {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callbackTimeout)
		defer cancel()
	}
	data, err := encode(input)
	if err != nil {
		return err
	}
	p.mu.Lock()
	if len(p.pending) >= maxInflight {
		p.mu.Unlock()
		return imgateway.ErrUnavailable
	}
	id := p.next.Add(1)
	result := make(chan *pb.Response, 1)
	p.pending[id] = result
	// 分配 id 与入队必须原子有序，否则并发调用可能被对端视作重放。
	request := &pb.Request{Id: id, Operation: op, ProjectionJson: data}
	if deadline, ok := ctx.Deadline(); ok {
		request.DeadlineUnixNano = deadline.UnixNano()
	}
	select {
	case p.outgoing <- &packet{request: request}:
		err = nil
	default:
		err = imgateway.ErrUnavailable
	}
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, id); p.mu.Unlock() }()
	if err != nil {
		return err
	}
	return p.await(ctx, id, result, output)
}

func (p *peer) await(ctx context.Context, id uint64, result <-chan *pb.Response, output any) error {
	select {
	case <-p.ctx.Done():
		return imgateway.ErrUnavailable
	case <-ctx.Done():
		select {
		case p.outgoing <- &packet{cancel: &pb.Cancel{Id: id}}:
		default:
			p.stop()
		}
		return ctx.Err()
	case response := <-result:
		if err := localError(response.Error); err != nil {
			return err
		}
		return decode(response.ProjectionJson, output)
	}
}

func unavailableOnDisconnect(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return imgateway.ErrUnavailable
}
