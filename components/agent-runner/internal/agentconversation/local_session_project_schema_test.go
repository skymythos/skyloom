package agentconversation

import (
	"encoding/json"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/google/jsonschema-go/jsonschema"
)

func TestProjectToolSchemasKeepMutationAndEvidenceConstraints(t *testing.T) {
	t.Parallel()
	for _, value := range []struct {
		name, valid, invalid string
		readonly             bool
	}{
		{native.SessionToolProjectMemoryRecall, `{"query":"deployment"}`, `{"projectId":"foreign"}`, true},
		{native.SessionToolProjectMemoryRemember, `{"title":"decision","content":"evidence"}`, `{"title":"","content":""}`, false},
		{native.SessionToolProjectThreadGet, `{"threadId":"thread"}`, `{"threadId":"thread","parentConversationId":"foreign"}`, true},
		{native.SessionToolProjectThreadDeliveryGet, `{"threadId":"thread","deliveryId":"delivery"}`, `{"threadId":"thread"}`, true},
		{native.SessionToolProjectThreadDeliveryCapture, `{"threadId":"thread","deliveryId":"delivery"}`, `{"deliveryId":"delivery","expectedRevision":1}`, false},
		{native.SessionToolProjectThreadReview, `{"threadId":"thread","status":"accepted","note":"verified","expectedRevision":1,"deliveryId":"delivery","deliveryDigest":"digest","requirementsRevision":1,"executionGeneration":1}`, `{"threadId":"thread","status":"accepted","note":"no evidence","expectedRevision":1}`, false},
		{native.SessionToolProjectThreadDispatch, `{"workItemId":"issue/123","operationRevision":1,"objective":"implement","acceptanceCriteria":["verified"]}`, `{"workItemId":"issue/123","operationRevision":1,"objective":"implement","acceptanceCriteria":["verified"],"projectId":"foreign"}`, false},
		{native.SessionToolProjectThreadDispatchGet, `{"workItemId":"issue/123","operationRevision":1}`, `{"workItemId":"issue/123"}`, true},
		{native.SessionToolProjectThreadDispatchStop, `{"workItemId":"issue/123","operationRevision":1,"expectedRevision":2,"requestSha256":"digest"}`, `{"workItemId":"issue/123","operationRevision":1}`, false},
	} {
		t.Run(value.name, func(t *testing.T) {
			definition, ok := sessiontools.ProjectTool(value.name)
			if !ok || definition.ReadOnly != value.readonly {
				t.Fatalf("mutation advertised as a query: %+v", definition)
			}
			var schema jsonschema.Schema
			if json.Unmarshal([]byte(definition.InputSchema), &schema) != nil {
				t.Fatal("invalid schema")
			}
			resolved, err := schema.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, input := range []struct {
				raw   string
				valid bool
			}{{value.valid, true}, {value.invalid, false}, {`null`, false}} {
				var args any
				if json.Unmarshal([]byte(input.raw), &args) != nil {
					t.Fatal("invalid test input")
				}
				if err = resolved.Validate(args); (err == nil) != input.valid {
					t.Fatalf("input=%s validation=%v", input.raw, err)
				}
			}
		})
	}
	for _, name := range []string{"project_thread_dispatch_approve__v1", "project_thread_dispatch_decide__v1"} {
		if _, ok := sessiontools.ProjectTool(name); ok {
			t.Fatalf("approval exposed as local tool: %s", name)
		}
	}
}
