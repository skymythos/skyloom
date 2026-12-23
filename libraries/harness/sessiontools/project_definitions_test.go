package sessiontools

import (
	"encoding/json"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestProjectToolDefinitionsKeepReadAndCommandSeparation(t *testing.T) {
	for _, value := range []struct {
		name                    string
		readonly, threadCommand bool
	}{
		{native.SessionToolProjectMemoryRecall, true, false},
		{native.SessionToolProjectMemoryRemember, false, false},
		{native.SessionToolProjectThreadGet, true, false},
		{native.SessionToolProjectThreadDeliveryGet, true, false},
		{native.SessionToolProjectThreadDeliveryCapture, false, true},
		{native.SessionToolProjectThreadReview, false, true},
	} {
		t.Run(value.name, func(t *testing.T) {
			definition, ok := ProjectTool(value.name)
			if !ok || definition.ReadOnly != value.readonly || definition.ThreadCommand != value.threadCommand {
				t.Fatalf("incorrect tool permissions: %+v", definition)
			}
			var schema struct {
				Type                 string
				AdditionalProperties bool
			}
			if json.Unmarshal([]byte(definition.InputSchema), &schema) != nil || schema.Type != "object" || schema.AdditionalProperties || !json.Valid([]byte(definition.OutputSchema)) {
				t.Fatalf("project tool must use a closed object schema: %+v", definition)
			}
		})
	}
	for _, name := range []string{native.SessionToolProjectThreadDispatch, native.SessionToolProjectThreadDispatchGet, native.SessionToolProjectThreadDispatchStop} {
		definition, ok := ProjectTool(name)
		if !ok || definition.ReadOnly != (name == native.SessionToolProjectThreadDispatchGet) {
			t.Fatalf("dispatch declaration: %+v", definition)
		}
	}
	if _, ok := ProjectTool("project_thread_approve__v1"); ok {
		t.Fatal("user approval unexpectedly granted as a model tool")
	}
}
