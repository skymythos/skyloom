package workflowartifact

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

func TestEnglishWorkNodesPreserveExecutionContracts(t *testing.T) {
	files := englishArtifactFiles(t, "worknodes", len(platformStageVersions))
	for _, filename := range files {
		english, err := ParseWorkNode(readLocalizedArtifact(t, filename))
		if err != nil {
			t.Fatalf("ParseWorkNode(%s): %v", filename, err)
		}
		chinese, err := ParseWorkNode(readLocalizedArtifact(t, localizedCounterpart(filename)))
		if err != nil {
			t.Fatal(err)
		}
		if english.Name != chinese.Name+"-en" || english.SuggestedVersion != chinese.SuggestedVersion {
			t.Fatalf("localized identity %s = %s@%s", filename, english.Name, english.SuggestedVersion)
		}
		english.Spec.Title = chinese.Spec.Title
		if !reflect.DeepEqual(english.Spec, chinese.Spec) {
			t.Fatalf("English WorkNode changed the execution contract: %s", filename)
		}
	}
}

func TestEnglishFlowsReferenceEnglishWorkNodesAndPreserveContracts(t *testing.T) {
	names := make(map[string]bool)
	for _, filename := range englishArtifactFiles(t, "worknodes", len(platformStageVersions)) {
		worknode, err := ParseWorkNode(readLocalizedArtifact(t, filename))
		if err != nil {
			t.Fatal(err)
		}
		names[worknode.Name] = true
	}
	for _, filename := range englishArtifactFiles(t, "flows", 2) {
		english, err := ParseFlow(readLocalizedArtifact(t, filename))
		if err != nil {
			t.Fatal(err)
		}
		chinese, err := ParseFlow(readLocalizedArtifact(t, localizedCounterpart(filename)))
		if err != nil {
			t.Fatal(err)
		}
		if english.Name != chinese.Name+"-en" || english.SuggestedVersion != chinese.SuggestedVersion || len(english.Spec.WorkNodes) != len(chinese.Spec.WorkNodes) {
			t.Fatalf("localized Flow identity or node count changed: %s", filename)
		}
		english.Spec.Title, english.Spec.Description = chinese.Spec.Title, chinese.Spec.Description
		for index := range english.Spec.WorkNodes {
			node := &english.Spec.WorkNodes[index]
			if node.Template == nil || !names[node.Template.Name] {
				t.Fatalf("English Flow has an unresolved localized reference: %#v", node)
			}
			node.Title = chinese.Spec.WorkNodes[index].Title
			node.Template.Name = strings.TrimSuffix(node.Template.Name, "-en")
		}
		if !reflect.DeepEqual(english.Spec, chinese.Spec) {
			t.Fatalf("English Flow changed the execution contract: %s", filename)
		}
	}
}

func englishArtifactFiles(t *testing.T, kind string, count int) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "..", "..", "..", "ai-artifacts", "en", kind, "*.yaml"))
	if err != nil || len(files) != count {
		t.Fatalf("English %s artifacts = %v, want %d; %v", kind, files, count, err)
	}
	return files
}

func localizedCounterpart(filename string) string {
	return strings.Replace(filename, string(filepath.Separator)+"en"+string(filepath.Separator), string(filepath.Separator)+"zh-CN"+string(filepath.Separator), 1)
}

func readLocalizedArtifact(t *testing.T, filename string) []byte {
	t.Helper()
	content, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(filename, string(filepath.Separator)+"en"+string(filepath.Separator)) {
		for _, character := range string(content) {
			if unicode.Is(unicode.Han, character) {
				t.Fatalf("English artifact contains untranslated Chinese: %s", filename)
			}
		}
	}
	return content
}
