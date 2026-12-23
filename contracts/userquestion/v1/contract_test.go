package userquestionv1

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSchemaAndAnswerValidation(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","title":"部署参数","description":"确认值","additionalProperties":false,"properties":{"mode":{"type":"string","oneOf":[{"const":"safe","title":"安全"},{"const":"fast","title":"快速"}]},"note":{"type":"string","minLength":2,"maxLength":8,"pattern":"^[a-z]+$"},"count":{"type":"integer","minimum":1,"maximum":3},"tags":{"type":"array","items":{"type":"string","enum":["a","b"]},"minItems":1,"maxItems":2,"uniqueItems":true}},"required":["mode","note"]}`)
	if err := ValidateSchema(schema); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAnswers(schema, json.RawMessage(`{"mode":"safe","note":"abcd","count":2,"tags":["a","b"]}`)); err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{`{"mode":"other","note":"abcd"}`, `{"mode":"safe","note":"A"}`, `{"mode":"safe","note":"abcd","count":4}`, `{"mode":"safe","note":"abcd","tags":["a","a"]}`, `{"mode":"safe","note":"abcd","extra":true}`} {
		if ValidateAnswers(schema, json.RawMessage(answer)) == nil {
			t.Fatalf("accepted invalid answer %s", answer)
		}
	}
}

func TestQuestionSizeBudgetsAndDeliveryPrompt(t *testing.T) {
	base := CreateRequest{QuestionID: "q", IdempotencyKey: "k", WorkspaceID: "w", ConversationID: "c", TurnID: "t", WaitOwnerInstance: "i", Message: "选择", Schema: json.RawMessage(`{"type":"object","properties":{"note":{"type":"string"}},"required":["note"],"additionalProperties":false}`)}
	if ValidateCreate(base) != nil {
		t.Fatal("valid create rejected")
	}
	base.Message = strings.Repeat("<", MaxMessageJSONBytes)
	if ValidateCreate(base) == nil {
		t.Fatal("oversized encoded message accepted")
	}
	largeSchema := json.RawMessage(`{"type":"object","description":"` + strings.Repeat("x", MaxSchemaBytes) + `","properties":{"x":{"type":"string"}}}`)
	if ValidateSchema(largeSchema) == nil {
		t.Fatal("oversized schema accepted")
	}
	answers := json.RawMessage(`{"note":"` + strings.Repeat("中", 4000) + `"}`)
	if len(answers) >= MaxAnswersBytes {
		t.Fatal("fixture too large")
	}
	if ValidateAnswers(base.Schema, answers) != nil {
		t.Fatal("valid bounded answers rejected")
	}
	q := Question{ID: "q", State: StateAnswered, Schema: base.Schema, Answers: answers, WaitReason: "process interrupted", CreatedAt: time.Now()}
	prompt, err := DeliveryPrompt(q)
	if err != nil || len([]byte(prompt)) > MaxDeliveryPromptBytes || strings.Contains(prompt, "\\u4e2d") {
		t.Fatalf("delivery bytes=%d err=%v", len([]byte(prompt)), err)
	}
	tooLarge := json.RawMessage(`{"note":"` + strings.Repeat("x", MaxAnswersBytes) + `"}`)
	if ValidateAnswers(base.Schema, tooLarge) == nil {
		t.Fatal("oversized answers accepted")
	}
}

func TestMalformedOrUnsupportedSchemaRejected(t *testing.T) {
	for _, schema := range []string{`{`, `{"type":"object","properties":{"x":{"type":"object"}}}`, `{"type":"object","properties":{"x":{"type":"string","pattern":"["}}}`, `{"type":"object","properties":{"x":{"type":"string","ignored":true}}}`, `{"type":"object","properties":{"x":{"type":"number","minLength":1}}}`} {
		if ValidateSchema(json.RawMessage(schema)) == nil {
			t.Fatalf("accepted schema %s", schema)
		}
	}
}
