package team

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

// trustedReaders4771 are the functions that read a worker's binding for something that ACTS on it or labels by it: each goes
// through internal/bindingcache and reads no file by path of its own. A path read put back (os.ReadFile, os.Open, os.OpenFile,
// ioutil.ReadFile, readHostFile) is red here, whatever the file it names. smallFile is deliberately NOT in the list: the .git pointer
// read in filterreport.ReadBinding uses it (a pointer is not a binding). A smallFile put back in place of the binding read is caught
// by the behavioural tests, TestReadBindingIsRefusedNotTrustedWhenPlanted4771 (a planted file must be "not trusted"). Keyed
// path-relative-to-internal|Func.
var trustedReaders4771 = []string{
	"delivery/plaindir.go|plainBoundState",
	"delivery/plaindir.go|readTerminalRecordRefused",
	"delivery/relaunch_binding.go|WorktreeBindingIdentity",
	"delivery/binding.go|readBindingIDs",
	"cmd/orca/status.go|BoundAt",
	"cmd/orca/host_inventory.go|discoverHostInventory",
	"filterreport/binding.go|ReadBinding",
	"filterreport/binding.go|ReadNearestBinding",
}

var pathReads4771 = map[string]bool{"os.ReadFile": true, "os.Open": true, "os.OpenFile": true, "ioutil.ReadFile": true, "readHostFile": true}

func TestTrustedReadersDoNotReadByPath4771(t *testing.T) {
	internal := filepath.Join("..", "..")
	for _, key := range trustedReaders4771 {
		var file, fn string
		for i := range key {
			if key[i] == '|' {
				file, fn = key[:i], key[i+1:]
			}
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(internal, file), nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		found := false
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != fn {
				continue
			}
			found = true
			ast.Inspect(fd, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := ""
				switch c := call.Fun.(type) {
				case *ast.SelectorExpr:
					if id, ok := c.X.(*ast.Ident); ok {
						name = id.Name + "." + c.Sel.Name
					}
				case *ast.Ident:
					name = c.Name
				}
				if pathReads4771[name] {
					t.Errorf("%s reads a file by path (%s): a binding is read through internal/bindingcache", key, name)
				}
				return true
			})
		}
		if !found {
			t.Errorf("%s: no such function (renamed? update the list)", key)
		}
	}
	if _, err := os.Stat(internal); err != nil {
		t.Fatal(err)
	}
}
