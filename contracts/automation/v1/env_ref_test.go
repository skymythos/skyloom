package automation

import (
	"fmt"
	"reflect"
	"testing"
)

func TestEffectiveEnvironmentAndIDs(t *testing.T) {
	def := Definition{EnvironmentID: "prod", Graph: Graph{WorkNodes: []Node{
		{ID: "a"}, {ID: "b", EnvironmentID: "dev"}, {ID: "c", EnvironmentID: "dev"}, {ID: "d", EnvironmentID: "alpha"},
	}}}
	if got := EffectiveEnvironmentID(def, def.Graph.WorkNodes[0]); got != "prod" {
		t.Fatalf("默认环境 = %q", got)
	}
	if got := EffectiveEnvironmentID(def, def.Graph.WorkNodes[1]); got != "dev" {
		t.Fatalf("节点环境 = %q", got)
	}
	if got, want := EnvironmentIDs(def), []string{"alpha", "dev", "prod"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("EnvironmentIDs = %v", got)
	}
	if got := EnvironmentIDs(Definition{Graph: Graph{WorkNodes: []Node{{ID: "a"}}}}); len(got) != 0 {
		t.Fatalf("无环境时应为空：%v", got)
	}
}

func TestValidateApproval(t *testing.T) {
	many := make([]string, maxApprovers+1)
	for i := range many {
		many[i] = fmt.Sprintf("u%d", i)
	}
	cases := map[string]struct {
		a  *Approval
		ok bool
	}{
		"nil":           {nil, true},
		"空审批人":          {&Approval{When: "start"}, true},
		"两个审批人":         {&Approval{When: "start", Approvers: []string{"u1", "u2"}}, true},
		"When 不是 start": {&Approval{When: "end"}, false},
		"超过上限":          {&Approval{When: "start", Approvers: many}, false},
		"重复":            {&Approval{When: "start", Approvers: []string{"u1", "u1"}}, false},
		"空字符串":          {&Approval{When: "start", Approvers: []string{""}}, false},
	}
	for name, c := range cases {
		if err := validateApproval(c.a); (err == nil) != c.ok {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
