package team

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The binding cache is read only where this list says (cli#4769, closing #4765's search pin). The pin is on the IDENTIFIERS, not on
// the spelling of a read: any use, in any package of the CLI, of the names that point at the binding file or the plain directory's
// cache, of the readers, or of their string literals, has to sit in a function listed here (keyed by file and receiver.function).
// An alias, os.Open, os.OpenFile, a variable that holds the joined path, a package-level func var: each has to name one of these
// to reach the file, so each is caught. A new legitimate user is added here on purpose, with a reason.
//
// BindingFileName and PlainDirCacheName stay exported: the command package's tests name the file and directory this package owns
// rather than a second spelling (cli#1969 F10), and are inside the pin like the unexported ones.
var bindingCacheUsers4769 = map[string]string{
	"cmd/orca/host_inventory.go|discoverHostInventory":        "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"cmd/orca/status.go|<package>":                            "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"cmd/orca/status.go|BoundAt":                              "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"cmd/team/host_reset_report.go|bindingWorkerName":         "the reset report labels a worktree by its cache, through readBindingIn and the trust check",
	"cmd/team/host_reset_report.go|worktreeBindingDir":        "the reset report labels a worktree by its cache, through readBindingIn and the trust check",
	"cmd/team/state.go|<package>":                             "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|bindingPath":                           "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|cacheHandle.readBinding":               "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|clearBinding":                          "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|heldCachePath":                         "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|locateBinding":                         "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|readBindingAt":                         "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|readBindingFile":                       "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|readBindingIn":                         "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|untrustedCacheError":                   "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|updateBinding":                         "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|withBindingLockAt":                     "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|writeBinding":                          "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state_trust_unix.go|checkPlainCacheTrust":       "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state_trust_unix.go|readTrustedPlainBinding":    "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state_trust_windows.go|checkPlainCacheTrust":    "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state_trust_windows.go|readTrustedPlainBinding": "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"delivery/bindinglock.go|BindingPath":                     "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"delivery/deliver.go|<package>":                           "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"delivery/deliver.go|boundIDs":                            "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"delivery/plaindir.go|<package>":                          "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"delivery/plaindir.go|plainBoundIDs":                      "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"delivery/relaunch_binding.go|WorktreeBindingIdentity":    "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"filterreport/binding.go|ReadBinding":                     "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
	"filterreport/binding.go|ReadNearestBinding":              "a HOST-SIDE reader of another worker's binding by its own spelling, not through the trusted reader: listed so it is seen (follow-up issue)",
}

var bindingCacheNames4769 = map[string]bool{
	"BindingFileName": true, "bindingFileName": true, "PlainDirCacheName": true, "plainDirCacheName": true,
	"readBindingAt": true, "readTrustedPlainBinding": true, "readBindingRegular": true, "plainBindingReader": true,
}

var bindingCacheLiterals4769 = map[string]bool{"hadron-team-session.json": true, ".hadron-team": true}

// bindingCacheUses4769 lists every use in the non-test code under internal/ and cmd/ (outside generated code).
func bindingCacheUses4769(t *testing.T) map[string][]string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	uses := map[string][]string{}
	fset := token.NewFileSet()
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() && (rel == "internal/api/gen" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return perr
			}
			note := func(fn, what string) {
				key := strings.TrimPrefix(rel, "internal/") + "|" + fn
				uses[key] = append(uses[key], what)
			}
			for _, decl := range file.Decls {
				fnName := "<package>"
				if fd, ok := decl.(*ast.FuncDecl); ok {
					fnName = fd.Name.Name
					if fd.Recv != nil && len(fd.Recv.List) == 1 {
						recv := fd.Recv.List[0].Type
						if star, ok := recv.(*ast.StarExpr); ok {
							recv = star.X
						}
						if id, ok := recv.(*ast.Ident); ok {
							fnName = id.Name + "." + fnName
						}
					}
				}
				declared := map[*ast.Ident]bool{} // the names' own declarations are not uses
				ast.Inspect(decl, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.ValueSpec:
						for _, id := range x.Names {
							declared[id] = true
						}
					case *ast.FuncDecl:
						declared[x.Name] = true
					}
					return true
				})
				ast.Inspect(decl, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.Ident:
						if bindingCacheNames4769[x.Name] && !declared[x] {
							note(fnName, x.Name)
						}
					case *ast.BasicLit:
						if x.Kind == token.STRING {
							if v, err := strconv.Unquote(x.Value); err == nil && bindingCacheLiterals4769[v] {
								note(fnName, strconv.Quote(v))
							}
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return uses
}

func TestBindingCacheIsNamedOnlyWhereTheAllowListSays4769(t *testing.T) {
	uses := bindingCacheUses4769(t)
	var keys []string
	for k := range uses {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := bindingCacheUsers4769[k]; !ok {
			t.Errorf("%s names the binding cache (%s) and is not in the allow-list", k, strings.Join(uses[k], ", "))
		}
	}
	for k := range bindingCacheUsers4769 {
		if _, ok := uses[k]; !ok {
			t.Errorf("allow-list entry %s no longer names the binding cache: remove it", k)
		}
	}
}
