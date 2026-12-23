package agentbotv1

import (
	"strings"
	"testing"
)

func TestPlatformAssistantReceiptContract(t *testing.T) {
	valid := PlatformAssistantReceipt{DelegationID: "diagnosis-a", Status: "running", Question: "分析 task-a"}
	if !valid.Valid() {
		t.Fatal("running receipt rejected")
	}
	for _, status := range []string{"completed", "failed"} {
		receipt := valid
		receipt.Status, receipt.Report = status, "报告"
		if !receipt.Valid() {
			t.Fatalf("%s receipt rejected", status)
		}
	}
	for _, change := range []func(*PlatformAssistantReceipt){
		func(r *PlatformAssistantReceipt) { r.DelegationID = "" },
		func(r *PlatformAssistantReceipt) { r.Question = " " },
		func(r *PlatformAssistantReceipt) { r.ParentDelegationID = r.DelegationID },
		func(r *PlatformAssistantReceipt) { r.ParentDelegationID = strings.Repeat("x", 201) },
		func(r *PlatformAssistantReceipt) { r.Status = "unknown" },
		func(r *PlatformAssistantReceipt) { r.Status = "completed" },
		func(r *PlatformAssistantReceipt) { r.Report = "running must have no report" },
		func(r *PlatformAssistantReceipt) { r.Target = &PlatformAssistantTarget{} },
	} {
		receipt := valid
		change(&receipt)
		if receipt.Valid() {
			t.Fatalf("invalid receipt accepted: %#v", receipt)
		}
	}
}

func TestPlatformAssistantTargetContract(t *testing.T) {
	for _, target := range []*PlatformAssistantTarget{nil, {Kind: "task", ID: "task-a"}, {Kind: "task", ID: "task-a", WorkNodeID: "node-a", Attempt: 4, Generation: 1}, {Kind: "flow", ID: "flow-a"}} {
		if !target.Valid() {
			t.Fatalf("valid target rejected: %#v", target)
		}
	}
	for _, target := range []*PlatformAssistantTarget{
		{Kind: "task", ID: "task-a", Attempt: 4},
		{Kind: "task", ID: "task-a", WorkNodeID: "node-a", Generation: -1},
		{Kind: "flow", ID: "flow-a", WorkNodeID: "node-a"},
		{Kind: "task", ID: "task-a", WorkNodeID: " "},
		{Kind: "task", ID: "task-a", WorkNodeID: strings.Repeat("x", 257)},
		{Kind: "task", ID: "task-a ", WorkNodeID: "node-a"},
	} {
		if target.Valid() {
			t.Fatalf("invalid target accepted: %#v", target)
		}
	}
}
