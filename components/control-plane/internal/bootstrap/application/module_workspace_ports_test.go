package application

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// Every Set* port installation in the workspace module reports a nil or
// already-configured dependency as an error. This applies the main.go check
// to the code that moved out of Run.
func TestWorkspaceModuleChecksEveryPortInstallationError(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("module_workspace*.go")
	if err != nil {
		t.Fatal(err)
	}
	ignored := []string{}
	fileSet := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fileSet, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			statement, ok := node.(*ast.ExprStmt)
			if !ok {
				return true
			}
			call, ok := statement.X.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if ok && strings.HasPrefix(selector.Sel.Name, "Set") && selector.Sel.Name != "SetCloneDispatcher" {
				ignored = append(ignored, fileSet.Position(statement.Pos()).String()+" "+selector.Sel.Name)
			}
			return true
		})
	}
	if len(files) < 4 || len(ignored) > 0 {
		t.Fatalf("files %v; these port installations discard their error: %s", files, strings.Join(ignored, "; "))
	}
}
