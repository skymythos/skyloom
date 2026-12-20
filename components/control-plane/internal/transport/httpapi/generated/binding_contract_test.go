package generated

import (
	"encoding/json"
	"reflect"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestAutomationReferenceSDKRoundTripPreservesEmployeeAndLegacyIdentity(t *testing.T) {
	for _, sample := range []struct {
		name      string
		reference automation.AgentReference
	}{
		{"employee", automation.AgentReference{EmployeeID: "employee", EmployeeRevision: 7}},
		{"legacy", automation.AgentReference{AssetID: "asset", ReleaseID: "release", Version: "1.0.0", Digest: "digest"}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			raw, err := json.Marshal(sample.reference)
			if err != nil {
				t.Fatal(err)
			}
			var decoded AutomationAgentReference
			if err = json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(decoded)
			if err != nil {
				t.Fatal(err)
			}
			var recovered automation.AgentReference
			if err = json.Unmarshal(encoded, &recovered); err != nil || recovered != sample.reference {
				t.Fatal(recovered, err)
			}
			var view any
			if sample.name == "employee" {
				view, err = decoded.AsAutomationAgentReference0()
			} else {
				view, err = decoded.AsAutomationAgentReference1()
			}
			if err != nil {
				t.Fatal(err)
			}
			var replacement AutomationAgentReference
			if sample.name == "employee" {
				err = replacement.FromAutomationAgentReference0(view)
			} else {
				err = replacement.FromAutomationAgentReference1(view)
			}
			if err != nil {
				t.Fatal(err)
			}
			if sample.name == "employee" {
				err = replacement.MergeAutomationAgentReference0(map[string]any{"employeeRevision": 7})
			} else {
				err = replacement.MergeAutomationAgentReference1(map[string]any{"version": "1.0.0"})
			}
			if err != nil {
				t.Fatal(err)
			}
			encoded, err = json.Marshal(replacement)
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(encoded, &recovered); err != nil || recovered != sample.reference {
				t.Fatal("SDK union changed execution identity", recovered, err)
			}
		})
	}
}

func TestAutomationReferenceSDKRejectsMalformedFieldTypes(t *testing.T) {
	for _, raw := range []string{
		`[]`, `{"assetId":3}`, `{"releaseId":false}`, `{"version":[]}`, `{"digest":{}}`, `{"employeeId":3}`, `{"employeeRevision":"7"}`,
	} {
		var reference AutomationAgentReference
		if err := json.Unmarshal([]byte(raw), &reference); err == nil {
			t.Fatalf("malformed reference accepted: %s", raw)
		}
	}
	// Interface-valued union writers must surface JSON encoding errors before a caller sends a command.
	for _, employee := range []bool{true, false} {
		var reference AutomationAgentReference
		var err error
		if employee {
			err = reference.FromAutomationAgentReference0(make(chan int))
		} else {
			err = reference.FromAutomationAgentReference1(make(chan int))
		}
		if err == nil {
			t.Fatal("unsupported reference could be serialized")
		}
		if employee {
			err = reference.MergeAutomationAgentReference0(make(chan int))
		} else {
			err = reference.MergeAutomationAgentReference1(make(chan int))
		}
		if err == nil {
			t.Fatal("unsupported reference patch could be serialized")
		}
	}
}

func TestVariableSDKEnvelopeSupportsSafeProjectionCacheAndDeleteAcknowledgement(t *testing.T) {
	// A read projection omits literal.value; reconstructing or merging the SDK response must not invent an empty replacement.
	raw := []byte(`{"code":"ok","info":"","data":{"key":"TOKEN","binding":{"kind":"literal"},"configured":true,"secret":true,"revision":2,"updatedAt":"2026-11-12T00:00:00Z","resolution":{"status":"resolved","secret":true,"missingKeys":[]}}}`)
	var response Envelope
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	variable, err := response.Data.AsVariable()
	if err != nil || variable.Binding.Value != nil || !variable.Binding.Kind.Valid() || !variable.Resolution.Status.Valid() {
		t.Fatal(variable, err)
	}
	var cached Envelope_Data
	if err = cached.FromVariable(variable); err != nil {
		t.Fatal(err)
	}
	variable.Revision++
	if err = cached.MergeVariable(variable); err != nil {
		t.Fatal(err)
	}
	updated, err := cached.AsVariable()
	if err != nil || updated.Revision != 3 || updated.Binding.Value != nil {
		t.Fatal(updated, err)
	}
	var listed ListEnvelope_Data_Item
	if err = listed.FromVariable(updated); err != nil {
		t.Fatal(err)
	}
	updated.Binding = ValueBinding{Kind: ValueBindingKindEnvRef, Key: new("NEXT")}
	updated.Resolution = VariableResolution{Status: VariableResolutionStatusMissing, Secret: true, MissingKeys: []string{"NEXT"}}
	if err = listed.MergeVariable(updated); err != nil {
		t.Fatal(err)
	}
	alias, err := listed.AsVariable()
	if err != nil || alias.Binding.Key == nil || *alias.Binding.Key != "NEXT" || !alias.Binding.Kind.Valid() || !alias.Resolution.Status.Valid() {
		t.Fatal(alias, err)
	}
	encoded, err := json.Marshal(ListEnvelope{Code: "ok", Data: []ListEnvelope_Data_Item{listed}})
	if err != nil {
		t.Fatal(err)
	}
	var list ListEnvelope
	if err = json.Unmarshal(encoded, &list); err != nil || len(list.Data) != 1 {
		t.Fatal(err)
	}
	projected, err := list.Data[0].AsVariable()
	if err != nil || !reflect.DeepEqual(projected, alias) {
		t.Fatal(projected, err)
	}
	var acknowledged Envelope_Data
	if err = acknowledged.FromVariableDeleted(VariableDeleted{Key: variable.Key}); err != nil {
		t.Fatal(err)
	}
	if err = acknowledged.MergeVariableDeleted(VariableDeleted{Key: variable.Key}); err != nil {
		t.Fatal(err)
	}
	deleted, err := acknowledged.AsVariableDeleted()
	if err != nil || deleted.Key != variable.Key {
		t.Fatal(deleted, err)
	}
}

func TestVariableSDKRejectsBrokenResponseTypesAndRetainsLegacyCycleStatus(t *testing.T) {
	var response Envelope
	if err := json.Unmarshal([]byte(`{"code":"ok","info":"","data":{"key":3}}`), &response); err != nil {
		t.Fatal(err)
	}
	if _, err := response.Data.AsVariable(); err == nil {
		t.Fatal("malformed variable response accepted")
	}
	if _, err := response.Data.AsVariableDeleted(); err == nil {
		t.Fatal("malformed deletion acknowledgement accepted")
	}
	var list ListEnvelope
	if err := json.Unmarshal([]byte(`{"code":"ok","info":"","data":[{"key":3}]}`), &list); err != nil {
		t.Fatal(err)
	}
	if _, err := list.Data[0].AsVariable(); err == nil {
		t.Fatal("malformed list item accepted")
	}
	raw := `{"key":"OLD_ALIAS","binding":{"kind":"envRef","key":"OLD_ALIAS"},"configured":true,"secret":true,"revision":4,"updatedAt":"2026-11-12T00:00:00Z","resolution":{"status":"cycle","secret":true,"missingKeys":["OLD_ALIAS"]}}`
	var legacy Variable
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil || !legacy.Resolution.Status.Valid() {
		t.Fatal(legacy, err)
	}
	legacy.Resolution.Status = "unknown"
	legacy.Binding.Kind = "unknown"
	if legacy.Resolution.Status.Valid() || legacy.Binding.Kind.Valid() {
		t.Fatal("unsupported future response state silently accepted")
	}
}
