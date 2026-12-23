package workflowartifact

import (
	"strings"
	"testing"
)

var inlineWorkNodeArtifacts = map[string]struct {
	version string
	yaml    string
}{
	"backend-requirement-analysis.yaml": {
		version: "1.1.0",
		yaml: `apiVersion: fusion.io/v1alpha1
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
  prompt: Analyze the task requirements and write structured outputs.
`,
	},
	"backend-delivery.yaml": {
		version: "1.2.0",
		yaml: `apiVersion: fusion.io/v1alpha1
kind: WorkNode
metadata: {name: backend-delivery, version: 1.2.0}
spec:
  title: 交付
  model: task-default
  skills: []
  mcp: []
  allowSubagents: false
  subagents: []
  unitGate: test
  timeout: 30 min
  prompt: Return the WorkNode result for the Runner-controlled publication step.
`,
	},
}

func TestPlatformStageArtifactsParseIndependently(t *testing.T) {
	for filename, fixture := range inlineWorkNodeArtifacts {
		artifact, parseErr := ParseWorkNode([]byte(fixture.yaml))
		if parseErr != nil {
			t.Fatalf("ParseWorkNode(%s): %v", filename, parseErr)
		}
		if artifact.Name == "" || artifact.SuggestedVersion != fixture.version || artifact.Spec.Title == "" {
			t.Fatalf("ParseWorkNode(%s) = %#v", filename, artifact)
		}
		if artifact.Name == "backend-delivery" && (!strings.Contains(artifact.Spec.Prompt, "Runner-controlled publication step") || !strings.Contains(artifact.Spec.Prompt, "WorkNode result")) {
			t.Fatalf("backend-delivery prompt does not preserve the WorkNode publication boundary: %q", artifact.Spec.Prompt)
		}
	}
}

func TestWorkNodeDescriptionParsesFromArtifact(t *testing.T) {
	content := []byte(`apiVersion: fusion.io/v1alpha1
kind: WorkNode
metadata: {name: described-review, version: 1.0.0}
spec:
  title: Review
  description: Checks the change before delivery.
  model: task-default
  skills: []
  mcp: []
  allowSubagents: false
  subagents: []
  unitGate: test
  timeout: 30 min
  prompt: Review the change.
`)
	artifact, err := ParseWorkNode(content)
	if err != nil || artifact.Spec.Description != "Checks the change before delivery." {
		t.Fatalf("ParseWorkNode(description) = %#v, %v", artifact, err)
	}
}

func TestPlatformFlowArtifactTracksLatestWorkNodeReferences(t *testing.T) {
	content := []byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: backend-tdd, version: 1.3.0}
spec:
  title: Backend TDD
  description: Five WorkNode pipeline ending with PR/MR delivery.
  worknodes:
    - {id: requirements, title: Requirements, kind: template, template: {name: backend-requirement-analysis}, outputs: [requirements]}
    - {id: implement, title: Implement, kind: template, template: {name: backend-tdd-implementation}, outputs: [patch]}
    - {id: review, title: Review, kind: template, template: {name: backend-independent-review}, outputs: [verdict]}
    - {id: e2e, title: E2E, kind: template, template: {name: backend-e2e-verification}, outputs: [report]}
    - {id: delivery, title: Delivery, kind: template, template: {name: backend-delivery}, outputs: [summary]}
`)
	artifact, err := ParseFlow(content)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Name != "backend-tdd" || artifact.SuggestedVersion != "1.3.0" || len(artifact.Spec.WorkNodes) != 5 || !strings.Contains(artifact.Spec.Description, "WorkNode") || !strings.Contains(artifact.Spec.Description, "PR/MR") {
		t.Fatalf("Flow artifact = %#v", artifact)
	}
	for _, worknode := range artifact.Spec.WorkNodes {
		if worknode.Template == nil || worknode.Template.Digest != "" || worknode.Template.Version != "latest" {
			t.Fatalf("Flow WorkNode %s reference = %#v", worknode.ID, worknode.Template)
		}
		if worknode.Prompt != "" || worknode.Model != "" || worknode.AgentRuntime.Name != "" || len(worknode.Skills) != 0 || len(worknode.MCP) != 0 {
			t.Fatalf("Flow WorkNode %s retained WorkNode execution profile = %#v", worknode.ID, worknode)
		}
	}
}

func TestBackendTDDV2ArtifactCarriesSixStageContracts(t *testing.T) {
	content := []byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: backend-tdd, version: 2.0.0}
spec:
  title: Backend TDD v2
  worknodes:
    - {id: requirements, title: Requirements, kind: template, template: {name: backend-requirement-analysis-2}, inputs: [task.requirements], outputs: [requirements-json]}
    - {id: design, title: Design, kind: template, template: {name: backend-technical-design-2}, outputs: [design-json]}
    - {id: implement, title: Implement, kind: template, template: {name: backend-tdd-implementation-2}, outputs: [patch]}
    - {id: review, title: Review, kind: template, template: {name: backend-independent-review-2}, outputs: [verdict-json]}
    - {id: e2e, title: E2E, kind: template, template: {name: backend-e2e-verification-2}, outputs: [report-json]}
    - id: delivery
      title: Delivery
      kind: template
      template: {name: backend-delivery-2}
      outputs: [mr-publication-json]
      outputContracts:
        mr-publication-json:
          mediaType: application/json
          schemaRef: fusion.backend-tdd/mr-publication/v1
          schemaDigest: 77b6f35c5005ea7c4c09d1a37da2ff4be5ba6d851a3fb5c84d8cbea5c7db450c
          gateKind: mr-publication
          required: true
`)
	artifact, err := ParseFlow(content)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Name != "backend-tdd" || artifact.SuggestedVersion != "2.0.0" || len(artifact.Spec.WorkNodes) != 6 {
		t.Fatalf("Flow artifact = %#v", artifact)
	}
	for _, worknode := range artifact.Spec.WorkNodes {
		if worknode.Template == nil || worknode.Template.Version != "latest" || worknode.Prompt != "" || worknode.Model != "" {
			t.Fatalf("v2 Flow WorkNode = %#v", worknode)
		}
	}
	requirements := artifact.Spec.WorkNodes[0]
	if len(requirements.Inputs) != 1 || requirements.Inputs[0] != "task.requirements" {
		t.Fatalf("requirements inputs = %#v, want frozen requirement snapshot", requirements.Inputs)
	}
	delivery := artifact.Spec.WorkNodes[len(artifact.Spec.WorkNodes)-1]
	contract, exists := delivery.OutputContracts["mr-publication-json"]
	if !exists || contract.GateKind != "mr-publication" || contract.MediaType != "application/json" || !contract.Required {
		t.Fatalf("delivery contract = %#v", contract)
	}
}

func TestFlowArtifactCarriesInputContract(t *testing.T) {
	content := []byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: input-flow, version: 1.0.0}
spec:
  title: Input flow
  inputs:
    request: {type: markdown}
    repository: {type: git-ref, required: false}
  worknodes:
    - id: implement
      title: Implement
      kind: generated
      prompt: Implement the request
      model: coding
      outputs: [patch]
`)
	artifact, err := ParseFlow(content)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Spec.Inputs["request"].Type != "markdown" || artifact.Spec.Inputs["repository"].Required == nil || *artifact.Spec.Inputs["repository"].Required {
		t.Fatalf("Flow inputs = %#v", artifact.Spec.Inputs)
	}
}

func TestFlowArtifactPreservesArtifactOutputContracts(t *testing.T) {
	content := []byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: contract-flow, version: 2.0.0}
spec:
  title: Contract flow
  worknodes:
    - id: review
      title: Review
      kind: generated
      prompt: Review the change
      model: coding
      outputs: [review-verdict]
      outputContracts:
        review-verdict:
          mediaType: application/json
          schemaRef: fusion.backend-tdd/review-verdict/v1
          schemaDigest: 77b6f35c5005ea7c4c09d1a37da2ff4be5ba6d851a3fb5c84d8cbea5c7db450c
          gateKind: review-verdict
          required: true
`)
	artifact, err := ParseFlow(content)
	if err != nil {
		t.Fatal(err)
	}
	contract, exists := artifact.Spec.WorkNodes[0].OutputContracts["review-verdict"]
	if !exists || contract.MediaType != "application/json" || contract.SchemaRef != "fusion.backend-tdd/review-verdict/v1" || contract.GateKind != "review-verdict" || !contract.Required {
		t.Fatalf("output contract = %#v", contract)
	}
}

func TestFlowArtifactPreservesCompletionApproval(t *testing.T) {
	content := []byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: approval-flow, version: 2.0.0}
spec:
  title: Approval flow
  worknodes:
    - id: design
      title: Design
      kind: generated
      prompt: Design the change
      model: coding
      outputs: [technical-design-json]
      completionApproval:
        artifact: technical-design-json
        timeout: PT24H
        onTimeout: fail-task
        enabledWhenInput: design_approval
`)
	artifact, err := ParseFlow(content)
	if err != nil {
		t.Fatal(err)
	}
	approval := artifact.Spec.WorkNodes[0].CompletionApproval
	if approval == nil || approval.Artifact != "technical-design-json" || approval.Timeout != "PT24H" || approval.OnTimeout != "fail-task" || approval.EnabledWhenInput != "design_approval" {
		t.Fatalf("completion approval = %#v", approval)
	}
}

func TestParserAcceptsMovableLatestReferences(t *testing.T) {
	worknode, err := ParseWorkNode([]byte(`apiVersion: fusion.io/v1alpha1
kind: WorkNode
metadata: {name: latest-worknode, version: 1.0.0}
spec:
  title: Latest worknode
  model: task-default
  skills: [code-review@latest]
  mcp: []
  allowSubagents: false
  subagents: []
  unitGate: test
  timeout: 30 min
  prompt: Review the change.
  agentRuntime: codex
`))
	if err != nil || worknode.Spec.Skills[0] != "code-review@latest" {
		t.Fatalf("ParseWorkNode(latest) = %#v, %v", worknode, err)
	}
	flow, err := ParseFlow([]byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: latest-flow, version: 1.0.0}
spec:
  title: Latest flow
  worknodes:
    - id: review
      title: Review
      kind: template
      template: {name: latest-worknode, version: latest}
      prompt: stale prompt
      model: stale-model
      outputs: [review]
      skills: [stale-skill@1.0.0]
`))
	if err != nil || flow.Spec.WorkNodes[0].Template.Version != "latest" || flow.Spec.WorkNodes[0].Template.Digest != "" {
		t.Fatalf("ParseFlow(latest) = %#v, %v", flow, err)
	}
	if got := flow.Spec.WorkNodes[0]; got.Prompt != "" || got.Model != "" || len(got.Skills) != 0 {
		t.Fatalf("ParseFlow(latest) retained execution profile = %#v", got)
	}
}

func TestParserTreatsOmittedStageVersionAsLatest(t *testing.T) {
	flow, err := ParseFlow([]byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: default-latest-flow, version: 1.0.0}
spec:
  title: Default latest flow
  worknodes:
    - id: review
      title: Review
      kind: template
      template: {name: latest-worknode}
      outputs: [review]
`))
	if err != nil || flow.Spec.WorkNodes[0].Template.Version != "latest" || flow.Spec.WorkNodes[0].Template.Digest != "" {
		t.Fatalf("ParseFlow(omitted version) = %#v, %v", flow, err)
	}
}

func TestParserRejectsDigestWhenStageVersionIsOmitted(t *testing.T) {
	_, err := ParseFlow([]byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: default-latest-flow, version: 1.0.0}
spec:
  title: Default latest flow
  worknodes:
    - id: review
      title: Review
      kind: template
      template: {name: latest-worknode, digest: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}
      model: task-default
      outputs: [review]
`))
	if err == nil {
		t.Fatal("ParseFlow accepted a digest on an omitted latest reference")
	}
}

func TestParserRejectsDigestOnLatestWorkNodeReference(t *testing.T) {
	_, err := ParseFlow([]byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: latest-flow, version: 1.0.0}
spec:
  title: Latest flow
  worknodes:
    - id: review
      title: Review
      kind: template
      template: {name: latest-worknode, version: latest, digest: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}
      model: task-default
      outputs: [review]
`))
	if err == nil {
		t.Fatal("ParseFlow accepted a digest on a movable latest reference")
	}
}

func TestParserRejectsUnknownFieldsAndBundles(t *testing.T) {
	for _, content := range []string{
		"apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata: {name: sample, version: 1.0.0}\nunknown: true\nspec: {}\n",
		"apiVersion: fusion.io/v1alpha1\nkind: WorkflowBundle\nmetadata: {name: sample, version: 1.0.0}\nspec: {}\n",
	} {
		if _, err := ParseWorkNode([]byte(content)); err == nil {
			t.Fatalf("ParseWorkNode accepted %q", content)
		}
	}
}

func TestParserRejectsObsoleteStageVocabulary(t *testing.T) {
	legacyWorkNode := `apiVersion: fusion.io/v1alpha1
kind: Stage
metadata: {name: sample, version: 1.0.0}
spec: {title: Sample, model: task-default, unitGate: test, timeout: PT30M, prompt: Run}
`
	if _, err := ParseWorkNode([]byte(legacyWorkNode)); err == nil {
		t.Fatal("ParseWorkNode accepted obsolete kind Stage")
	}

	for name, fields := range map[string]string{
		"legacy-only": "stages:\n    - {id: run, title: Run, kind: generated, model: task-default, prompt: Run, outputs: [result]}",
		"mixed":       "worknodes:\n    - {id: run, title: Run, kind: generated, model: task-default, prompt: Run, outputs: [result]}\n  stages:\n    - {id: old, title: Old, kind: generated, model: task-default, prompt: Old, outputs: [result]}",
	} {
		content := "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata: {name: sample, version: 1.0.0}\nspec:\n  title: Sample\n  " + fields + "\n"
		if _, err := ParseFlow([]byte(content)); err == nil {
			t.Fatalf("ParseFlow accepted %s stages field", name)
		}
	}
}

func TestDraftParsersAllowOmittedMetadataVersionAndRejectUnknownScope(t *testing.T) {
	workNodeDoc, err := ParseDraftWorkNode([]byte(`apiVersion: fusion.io/v1alpha1
kind: WorkNode
metadata: {name: draft-node}
spec: {title: Draft Node, model: task-default, unitGate: manual, timeout: PT30M, prompt: Run check}
`))
	if err != nil || workNodeDoc.Name != "draft-node" || workNodeDoc.SuggestedVersion != "" {
		t.Fatalf("ParseDraftWorkNode(omitted version) = %#v, %v", workNodeDoc, err)
	}
	flowDoc, err := ParseDraftFlow([]byte(`apiVersion: fusion.io/v1alpha1
kind: Flow
metadata: {name: draft-flow}
spec:
  title: Draft Flow
  worknodes:
    - {id: step, title: Step, kind: generated, model: task-default, prompt: Run, outputs: [result]}
`))
	if err != nil || flowDoc.Name != "draft-flow" || flowDoc.SuggestedVersion != "" {
		t.Fatalf("ParseDraftFlow(omitted version) = %#v, %v", flowDoc, err)
	}
	if _, err := ParseDraftWorkNode([]byte("apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata: {name: bad, version: not-semver}\nspec: {title: Bad, model: task-default, unitGate: manual, timeout: PT30M, prompt: Run}\n")); err == nil {
		t.Fatal("ParseDraftWorkNode accepted invalid non-empty version")
	}
	if _, err := ParseDraftWorkNode([]byte("apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata: {name: bad, scope: workspace_private}\nspec: {title: Bad, model: task-default, unitGate: manual, timeout: PT30M, prompt: Run}\n")); err == nil {
		t.Fatal("ParseDraftWorkNode accepted unknown metadata.scope field")
	}
}
