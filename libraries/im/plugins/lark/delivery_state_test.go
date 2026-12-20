package lark

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestAdvanceDeliveryCreateAndSendDoNotConsumeCardSequence(t *testing.T) {
	create := cardOperation{Sequence: 0, UUID: "create-1", Kind: "create"}
	delivery, err := advanceDelivery(replyDelivery{}, replyDelivery{Pending: &create})
	if err != nil {
		t.Fatalf("advanceDelivery(create intent) = %v", err)
	}
	delivery, err = advanceDelivery(delivery, replyDelivery{CardID: "card-1", Sequence: 0})
	if err != nil || delivery.Sequence != 0 || delivery.Pending != nil {
		t.Fatalf("advanceDelivery(create success) = %#v, %v", delivery, err)
	}
	send := cardOperation{Sequence: 0, UUID: "send-1", Kind: "send"}
	delivery, err = advanceDelivery(delivery, replyDelivery{CardID: "card-1", Pending: &send})
	if err != nil {
		t.Fatalf("advanceDelivery(send intent) = %v", err)
	}
	delivery, err = advanceDelivery(delivery, replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 0})
	if err != nil || delivery.Sequence != 0 || delivery.Pending != nil {
		t.Fatalf("advanceDelivery(send success) = %#v, %v", delivery, err)
	}
}

func TestAdvanceDeliveryRecoversClosedContentAsSameSequenceUpdate(t *testing.T) {
	content := cardOperation{Sequence: 1, UUID: "content-1", Kind: "content", Text: "delta"}
	delivery, err := advanceDelivery(replyDelivery{}, replyDelivery{Pending: &content})
	if err != nil {
		t.Fatalf("advanceDelivery(content intent) = %v", err)
	}
	update := cardOperation{Sequence: 1, UUID: "update-1", Kind: "update", Text: "delta"}
	delivery, err = advanceDelivery(delivery, replyDelivery{Pending: &update})
	if err != nil {
		t.Fatalf("advanceDelivery(content closed recovery) = %v", err)
	}
	delivery, err = advanceDelivery(delivery, replyDelivery{Sequence: 1})
	if err != nil || delivery.Sequence != 1 || delivery.Pending != nil {
		t.Fatalf("advanceDelivery(update success) = %#v, %v", delivery, err)
	}
}

func TestAdvanceDeliveryRejectsIncompatibleCheckpoints(t *testing.T) {
	pending := cardOperation{Sequence: 3, UUID: "content-3", Kind: "content", Text: "delta"}
	cases := []struct {
		name      string
		current   replyDelivery
		requested replyDelivery
	}{
		{
			name:      "倒序号",
			current:   replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 3},
			requested: replyDelivery{Sequence: 2},
		},
		{
			name:      "更换卡片",
			current:   replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 3},
			requested: replyDelivery{CardID: "card-2", Sequence: 3},
		},
		{
			name:      "修改待执行操作",
			current:   replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 2, Pending: &pending},
			requested: replyDelivery{Sequence: 2, Pending: &cardOperation{Sequence: 3, UUID: "content-other", Kind: "content", Text: "changed"}},
		},
		{
			name:      "重开已关闭卡片",
			current:   replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 3, Closed: true},
			requested: replyDelivery{Sequence: 3, Closed: false},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := advanceDelivery(testCase.current, testCase.requested); !errors.Is(err, imgateway.ErrConflict) {
				t.Fatalf("advanceDelivery() = %v, want ErrConflict", err)
			}
		})
	}
}

func TestAdvanceAssistantDeliveryPreservesVersionAndTerminalFencing(t *testing.T) {
	current := replyDelivery{CardID: "card-1", MessageID: "message-1", Sequence: 3, Closed: true, Mutable: true,
		AssistantTurnID: "turn-1", AssistantState: "completed", AssistantVersion: 4, AssistantText: "final"}
	legacy, err := advanceDelivery(current, replyDelivery{Sequence: 3, Closed: true, Mutable: true})
	if err != nil || legacy.AssistantTurnID != "turn-1" || legacy.AssistantVersion != 4 {
		t.Fatalf("legacy=%+v err=%v", legacy, err)
	}
	for _, change := range []func(*replyDelivery){
		func(next *replyDelivery) { next.AssistantVersion = 3 },
		func(next *replyDelivery) { next.AssistantTurnID = "turn-2" },
		func(next *replyDelivery) { next.AssistantState = "running"; next.AssistantVersion = 5 },
		func(next *replyDelivery) {
			next.Pending = &cardOperation{Kind: "reopen", UUID: "reopen", Sequence: 4, AssistantTurnID: "turn-1", AssistantState: "running", AssistantVersion: 5}
		},
	} {
		next := current
		change(&next)
		if _, err := advanceDelivery(current, next); !errors.Is(err, imgateway.ErrConflict) {
			t.Fatalf("next=%+v err=%v", next, err)
		}
	}
}
