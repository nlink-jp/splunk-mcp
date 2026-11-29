package toolerr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// Every Code* constant this package declares is distinct and non-empty: a
// duplicate would make two failures indistinguishable to a client that
// branches on the code. The names are read from the source, so a constant
// added later is checked too; the values are the compiled ones.
func TestCodesAreDistinct(t *testing.T) {
	values := map[string]string{
		"CodeInvalidArguments": CodeInvalidArguments, "CodeMissingArgument": CodeMissingArgument,
		"CodeSavedSearchNotFound": CodeSavedSearchNotFound, "CodeUnsafeSPL": CodeUnsafeSPL, "CodeSplunkAPI": CodeSplunkAPI,
		"CodeJobNotFound": CodeJobNotFound, "CodeJobNotDone": CodeJobNotDone, "CodeJobFailed": CodeJobFailed,
		"CodeWaitTimeout": CodeWaitTimeout,
	}
	file, err := parser.ParseFile(token.NewFileSet(), "toolerr.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, d := range file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			for _, n := range spec.(*ast.ValueSpec).Names {
				v, ok := values[n.Name]
				if !ok {
					t.Errorf("%s is not in this test's table; add it", n.Name)
					continue
				}
				if v == "" || seen[v] != "" {
					t.Errorf("%s = %q is empty or repeats %s", n.Name, v, seen[v])
				}
				seen[v] = n.Name
			}
		}
	}
	if len(seen) != len(values) {
		t.Errorf("the source declares %d codes, the table %d", len(seen), len(values))
	}
}
