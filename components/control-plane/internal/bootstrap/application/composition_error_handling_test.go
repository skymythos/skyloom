package application

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// Every Set* port installation in the composition root reports a nil or
// already-configured dependency as an error. Discarding one of those errors
// leaves the process running with a silently missing port — for SetRoutines
// that means an assistant's Environment change never reaches its 例行任务
// triggers. This pins the shape: no Set* call in main.go or the assemble_*.go
// layer files may stand as a bare statement whose error nobody reads.
func TestCompositionRootChecksEveryPortInstallationError(t *testing.T) {
	t.Parallel()
	layers, err := filepath.Glob("assemble_*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) == 0 {
		t.Fatal("no assemble_*.go layer files found")
	}
	kept := []string{}
	for _, name := range append([]string{"main.go"}, layers...) {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		for _, entry := range bareSetCalls(t, name) {
			// SetCloneDispatcher returns nothing, so it is legitimately a bare statement.
			if !strings.HasSuffix(entry, "SetCloneDispatcher") {
				kept = append(kept, entry)
			}
		}
	}
	if len(kept) > 0 {
		t.Fatalf("these port installations discard their error: %s", strings.Join(kept, "; "))
	}
}

// bareSetCalls 返回文件中作为独立语句、丢弃返回值的 Set<Something> 调用。
func bareSetCalls(t *testing.T, name string) []string {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, filepath.Clean(name), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ignored := []string{}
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
		// "Set" alone is http.Header.Set, which returns nothing; the port
		// installations are all Set<Something>.
		if !ok || !strings.HasPrefix(selector.Sel.Name, "Set") || selector.Sel.Name == "Set" {
			return true
		}
		ignored = append(ignored, fileSet.Position(statement.Pos()).String()+" "+selector.Sel.Name)
		return true
	})
	return ignored
}
