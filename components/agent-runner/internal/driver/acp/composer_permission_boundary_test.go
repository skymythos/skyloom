package acpdriver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	dag "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestComposerPermissionRejectsStaleMalformedOrPersistentApproval(t *testing.T) {
	var input acp.RequestPermissionRequest
	if err := json.Unmarshal([]byte(`{"sessionId":"s","toolCall":{"toolCallId":"write","title":"private-secret","kind":"edit"},"options":[{"optionId":"once","name":"Once","kind":"allow_once"},{"optionId":"always","name":"Always","kind":"allow_always"}]}`), &input); err != nil {
		t.Fatal(err)
	}
	d := &Driver{}
	for _, answer := range []uq.Question{{State: uq.StateCancelled}, {State: uq.StateAnswered, Answers: []byte(`{`)}, {State: uq.StateAnswered, Answers: []byte(`{"decision":"always"}`)}, {State: uq.StateAnswered, Answers: []byte(`{"decision":"invented"}`)}} {
		req := dag.StageRequest{Model: dag.ModelSelection{Composer: &native.ComposerSelection{ActionMode: "confirm_each"}}, AskQuestion: func(context.Context, string, string, json.RawMessage) (uq.Question, error) { return answer, nil }}
		result, err := d.composerPermission(t.Context(), req, input)
		raw, _ := json.Marshal(result)
		if err != nil || !strings.Contains(string(raw), "cancelled") {
			t.Fatal("unsafe approval", result, err)
		}
	}
	req := dag.StageRequest{Model: dag.ModelSelection{Composer: &native.ComposerSelection{ActionMode: "confirm_each"}}, AskQuestion: func(context.Context, string, string, json.RawMessage) (uq.Question, error) {
		return uq.Question{}, errors.New("question unavailable")
	}}
	if _, err := d.composerPermission(t.Context(), req, input); err == nil {
		t.Fatal("question error lost")
	}
	input.Options = input.Options[1:]
	if result, err := d.composerPermission(t.Context(), req, input); err != nil {
		t.Fatal(result, err)
	}
	title := strings.Repeat("中文", 300) + "private-secret"
	input.ToolCall.Title = &title
	if value := permissionTitle(input, "private-secret"); !utf8.ValidString(value) || len(value) > 512 || strings.Contains(value, "private-secret") {
		t.Fatal("invalid public permission title")
	}
}
