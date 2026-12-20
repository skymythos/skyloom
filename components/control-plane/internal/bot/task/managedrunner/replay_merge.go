package managedrunner

import (
	"container/heap"
	"context"
	"sync"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

const replayMergeStreamBuffer = 16

type replayStreamHead struct {
	nodeID  string
	attempt int
	rec     transcriptstore.EventRecord
	ch      <-chan transcriptstore.EventRecord
}

type replayHeadHeap []replayStreamHead

func (h replayHeadHeap) Len() int { return len(h) }

func (h replayHeadHeap) Less(i, j int) bool {
	if h[i].rec.Seq != h[j].rec.Seq {
		return h[i].rec.Seq < h[j].rec.Seq
	}
	if h[i].nodeID != h[j].nodeID {
		return h[i].nodeID < h[j].nodeID
	}
	return h[i].attempt < h[j].attempt
}

func (h replayHeadHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *replayHeadHeap) Push(x any) {
	*h = append(*h, x.(replayStreamHead))
}

func (h *replayHeadHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

func replayMergedStreams(
	ctx context.Context,
	blobs transcriptstore.BlobSink,
	taskID string,
	streams [][]transcriptstore.SegmentMeta,
	afterSeq uint64,
	projector *runEventProjector,
	out chan<- runnerport.Event,
) uint64 {
	lastSeq := afterSeq
	if len(streams) == 0 {
		return lastSeq
	}
	if len(streams) == 1 {
		key := streams[0][0].Key
		_ = transcriptstore.Replay(ctx, blobs, streams[0], 1, 0, func(r transcriptstore.EventRecord) error {
			emitReplayedRecord(ctx, taskID, key.NodeID, key.Attempt, r, afterSeq, projector, &lastSeq, out)
			return nil
		})
		return lastSeq
	}
	return kWayMergeReplay(ctx, blobs, taskID, streams, afterSeq, projector, out)
}

func kWayMergeReplay(
	ctx context.Context,
	blobs transcriptstore.BlobSink,
	taskID string,
	streams [][]transcriptstore.SegmentMeta,
	afterSeq uint64,
	projector *runEventProjector,
	out chan<- runnerport.Event,
) uint64 {
	lastSeq := afterSeq
	mergeCtx, cancelMerge := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancelMerge()
		wg.Wait()
	}()

	heads := initReplayHeap(mergeCtx, &wg, blobs, streams)
	for heads.Len() > 0 {
		if ctx.Err() != nil {
			return lastSeq
		}
		top := heap.Pop(heads).(replayStreamHead)
		emitReplayedRecord(ctx, taskID, top.nodeID, top.attempt, top.rec, afterSeq, projector, &lastSeq, out)
		select {
		case nextRec, ok := <-top.ch:
			if ok {
				top.rec = nextRec
				heap.Push(heads, top)
			}
		case <-ctx.Done():
			return lastSeq
		}
	}
	return lastSeq
}

func initReplayHeap(
	mergeCtx context.Context,
	wg *sync.WaitGroup,
	blobs transcriptstore.BlobSink,
	streams [][]transcriptstore.SegmentMeta,
) *replayHeadHeap {
	chs := make([]<-chan transcriptstore.EventRecord, len(streams))
	for i, streamSegs := range streams {
		ch := make(chan transcriptstore.EventRecord, replayMergeStreamBuffer)
		chs[i] = ch
		segs := streamSegs
		wg.Go(func() {
			defer close(ch)
			_ = transcriptstore.Replay(mergeCtx, blobs, segs, 1, 0, func(r transcriptstore.EventRecord) error {
				select {
				case ch <- r:
					return nil
				case <-mergeCtx.Done():
					return mergeCtx.Err()
				}
			})
		})
	}
	heads := &replayHeadHeap{}
	for i, ch := range chs {
		select {
		case rec, ok := <-ch:
			if !ok {
				continue
			}
			key := streams[i][0].Key
			*heads = append(*heads, replayStreamHead{
				nodeID:  key.NodeID,
				attempt: key.Attempt,
				rec:     rec,
				ch:      ch,
			})
		case <-mergeCtx.Done():
			return heads
		}
	}
	heap.Init(heads)
	return heads
}

func emitReplayedRecord(
	ctx context.Context,
	taskID, nodeID string,
	attempt int,
	r transcriptstore.EventRecord,
	afterSeq uint64,
	projector *runEventProjector,
	lastSeq *uint64,
	out chan<- runnerport.Event,
) {
	*lastSeq = max(*lastSeq, r.Seq)
	if projector == nil {
		if r.Seq <= afterSeq {
			return
		}
		sendEventNonBlocking(ctx, out, rawSessionEvent(taskID, nodeID, attempt, r, "", r.Payload))
		return
	}
	ev, ok := projector.projectRecord(ctx, taskID, nodeID, attempt, r)
	if !ok || r.Seq <= afterSeq {
		return
	}
	sendEventNonBlocking(ctx, out, ev)
}
