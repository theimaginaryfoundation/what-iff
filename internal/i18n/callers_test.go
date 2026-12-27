package i18n_test

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	i18n "github.com/theimaginaryfoundation/what-iff/internal/i18n"
)

const i18nImport = "github.com/theimaginaryfoundation/what-iff/internal/i18n"

// A message id with no entry in the bundles is returned as it is, without its values, so a missing
// entry is noticed only when someone needs that log line. This looks up every id the code names.
// Ids built at run time are not covered.
func TestEveryIDInTheCodeHasAMessage(t *testing.T) {
	found := 0
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil || !bytes.Contains(src, []byte(strconv.Quote(i18nImport))) {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for pos, id := range messageIDs(file) {
				found++
				if i18n.T(id) == id {
					t.Errorf("%s: no message for %q in internal/i18n/assets", fset.Position(pos), id)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found == 0 {
		t.Fatal("no message ids found: the scan no longer matches how the code calls this package")
	}
}

// messageIDs returns the literal ids a file passes to T, T1 to T5 and TWith.
func messageIDs(file *ast.File) map[token.Pos]string {
	name := "i18n"
	for _, imp := range file.Imports {
		if imp.Path.Value == strconv.Quote(i18nImport) && imp.Name != nil {
			name = imp.Name.Name
		}
	}
	ids := map[token.Pos]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		fn, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !strings.HasPrefix(fn.Sel.Name, "T") {
			return true
		}
		if pkg, ok := fn.X.(*ast.Ident); !ok || pkg.Name != name {
			return true
		}
		if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if id, err := strconv.Unquote(lit.Value); err == nil {
				ids[lit.Pos()] = id
			}
		}
		return true
	})
	return ids
}
