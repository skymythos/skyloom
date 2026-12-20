package workflowartifact

import (
	"reflect"
	"strings"
	"testing"
	"unicode"
)

func TestEnglishWorkNodesPreserveExecutionContracts(t *testing.T) {
	cases := []struct {
		name    string
		chinese string
		english string
	}{
		{
			name: "backend-requirement-analysis",
			chinese: `apiVersion: fusion.io/v1alpha1
kind: WorkNode
metadata: {name: backend-requirement-analysis, version: 1.1.0}
spec:
  title: 需求分析
  model: task-default
  skills: []
  mcp: []
  allowSubagents: false
  subagents: []
  unitGate: test
  timeout: 30 min
  prompt: Analyze requirements carefully.
`,
			english: `apiVersion: fusion.io/v1alpha1
kind: WorkNode
metadata: {name: backend-requirement-analysis-en, version: 1.1.0}
spec:
  title: Requirement Analysis
  model: task-default
  skills: []
  mcp: []
  allowSubagents: false
  subagents: []
  unitGate: test
  timeout: 30 min
  prompt: Analyze requirements carefully.
`,
		},
	}
	for _, tc := range cases {
		assertNoHan(t, tc.name, tc.english)
		english, err := ParseWorkNode([]byte(tc.english))
		if err != nil {
			t.Fatalf("ParseWorkNode(%s): %v", tc.name, err)
		}
		chinese, err := ParseWorkNode([]byte(tc.chinese))
		if err != nil {
			t.Fatal(err)
		}
		if english.Name != chinese.Name+"-en" || english.SuggestedVersion != chinese.SuggestedVersion {
			t.Fatalf("localized identity %s = %s@%s", tc.name, english.Name, english.SuggestedVersion)
		}
		english.Spec.Title = chinese.Spec.Title
		if !reflect.DeepEqual(english.Spec, chinese.Spec) {
			t.Fatalf("English WorkNode changed the execution contract: %s", tc.name)
		}
	}
}

func TestEnglishFlowsReferenceEnglishWorkNodesAndPreserveContracts(t *testing.T) {
	knownEnglishWorkNodes := map[string]bool{
		"backend-requirement-analysis-en": true,
		"backend-delivery-en":             true,
	}
	chineseFlow := `apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: backend-tdd, version: 1.3.0}
spec:
  title: 后端 TDD
  description: 面向后端任务的交付流程。
  worknodes:
    - {id: req, title: 需求分析, kind: template, template: {name: backend-requirement-analysis}, outputs: [requirements]}
    - {id: del, title: 交付, kind: template, template: {name: backend-delivery}, outputs: [summary]}
`
	englishFlow := `apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: backend-tdd-en, version: 1.3.0}
spec:
  title: Backend TDD
  description: Delivery flow for backend tasks.
  worknodes:
    - {id: req, title: Requirements, kind: template, template: {name: backend-requirement-analysis-en}, outputs: [requirements]}
    - {id: del, title: Delivery, kind: template, template: {name: backend-delivery-en}, outputs: [summary]}
`
	assertNoHan(t, "backend-tdd-en", englishFlow)
	english, err := ParseFlow([]byte(englishFlow))
	if err != nil {
		t.Fatal(err)
	}
	chinese, err := ParseFlow([]byte(chineseFlow))
	if err != nil {
		t.Fatal(err)
	}
	if english.Name != chinese.Name+"-en" || english.SuggestedVersion != chinese.SuggestedVersion || len(english.Spec.WorkNodes) != len(chinese.Spec.WorkNodes) {
		t.Fatalf("localized Flow identity or node count changed: %s", english.Name)
	}
	english.Spec.Title, english.Spec.Description = chinese.Spec.Title, chinese.Spec.Description
	for index := range english.Spec.WorkNodes {
		node := &english.Spec.WorkNodes[index]
		if node.Template == nil || !knownEnglishWorkNodes[node.Template.Name] {
			t.Fatalf("English Flow has an unresolved localized reference: %#v", node)
		}
		node.Title = chinese.Spec.WorkNodes[index].Title
		node.Template.Name = strings.TrimSuffix(node.Template.Name, "-en")
	}
	if !reflect.DeepEqual(english.Spec, chinese.Spec) {
		t.Fatalf("English Flow changed the execution contract: %s", english.Name)
	}
}

func assertNoHan(t *testing.T, name, content string) {
	t.Helper()
	for _, character := range content {
		if unicode.Is(unicode.Han, character) {
			t.Fatalf("English artifact contains untranslated Chinese: %s", name)
		}
	}
}
