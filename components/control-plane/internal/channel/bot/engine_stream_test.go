package botchannel

import (
	"context"
	"errors"
	"testing"
)

func TestEnginePublishesAnswerBeforeBackendCompletes(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	store.claimJob = testJob("stream", "介绍 Fusion")
	backend.processFn = func(ctx context.Context, _ Actor, session Session, input Input) (Result, error) {
		if input.Progress == nil {
			t.Fatal("model has no progress sink before completion")
		}
		if err := input.Progress(ctx, "我是 Fusion"); err != nil {
			return Result{}, err
		}
		if len(store.progress) < 2 || store.progress[len(store.progress)-1].Text != "我是 Fusion" {
			t.Fatalf("answer was not published while model was running: %+v", store.progress)
		}
		if len(store.finished) != 0 {
			t.Fatal("job completed before model returned")
		}
		return Result{Session: session, Text: "我是 Fusion 助手。"}, nil
	}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	final := store.finished[0].reply
	for _, progress := range store.progress {
		if !progress.Streaming || progress.ID != final.ID || progress.ReplyTo != final.ReplyTo {
			t.Fatalf("progress/final split card or route: %+v / %+v", progress, final)
		}
	}
	if final.Streaming {
		t.Fatal("final remains streaming")
	}
}

func TestEnginePollUpdatesOriginalCard(t *testing.T) {
	store, backend, sender := newEngineFakes()
	engine := testEngine(t, store, backend, sender)
	job := testJob("execution", "执行")
	store.claimJob = job
	backend.result = Result{Session: Session{Mode: "fusion-bot"}, Text: "已提交执行。", Execution: &Execution{ID: "turn"}}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	accepted := store.finished[0]
	if !accepted.reply.Streaming {
		t.Fatal("execution acknowledgement closed card")
	}
	store.claimJob = accepted.followup
	backend.pollResult = PollResult{Text: "已经检查了文件"}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(store.progress) == 0 || store.progress[len(store.progress)-1].ID != accepted.reply.ID || store.progress[len(store.progress)-1].Text != backend.pollResult.Text {
		t.Fatal("poll discarded partial answer or created another card")
	}
	store.claimJob = accepted.followup
	backend.pollResult = PollResult{Done: true, Text: "已完成"}
	if _, err := engine.StepJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	final := store.finished[len(store.finished)-1].reply
	if final.ID != accepted.reply.ID || final.Streaming {
		t.Fatal("poll completion split or did not close original card")
	}
}

func TestEngineProgressLeaseFailureStopsBackend(t *testing.T) {
	store, backend, sender := newEngineFakes()
	store.claimJob = testJob("lost", "你好")
	store.progressErr = ErrLeaseLost
	engine := testEngine(t, store, backend, sender)
	if _, err := engine.StepJob(t.Context()); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("want lost lease, got %v", err)
	}
	if backend.processCalls != 0 {
		t.Fatal("model ran without owning job")
	}
}
