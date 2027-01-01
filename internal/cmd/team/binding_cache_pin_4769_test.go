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
	"cmd/orca/host_inventory.go|discoverHostInventory":     "reads through internal/bindingcache (cli#4771 slice B): the trusted reader, no path read of its own (TestTrustedReadersDoNotReadByPath4771)",
	"cmd/orca/status.go|<package>":                         "reads through internal/bindingcache (cli#4771 slice A): the trusted reader; the constant aliases its name",
	"cmd/orca/status.go|BoundAt":                           "reads through internal/bindingcache (cli#4771 slice A): the trusted reader; the constant aliases its name",
	"cmd/team/host_reset_report.go|bindingWorkerName":      "the reset report labels a worktree by its cache, through readBindingIn and the trust check",
	"cmd/team/host_reset_report.go|worktreeBindingDir":     "the reset report labels a worktree by its cache, through readBindingIn and the trust check",
	"cmd/team/state.go|<package>":                          "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|bindingPath":                        "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|cacheHandle.readBinding":            "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|clearBinding":                       "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|heldCachePath":                      "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|locateBinding":                      "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|readBindingAt":                      "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|readBindingFile":                    "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|readBindingIn":                      "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|untrustedCacheError":                "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|updateBinding":                      "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|withBindingLockAt":                  "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state.go|writeBinding":                       "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state_trust.go|checkPlainCacheTrust":         "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state_trust.go|readBindingRegular":           "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"cmd/team/state_trust.go|readTrustedPlainBinding":      "the binding cache itself: its locator, reader, writer and trust checks (package team)",
	"delivery/binding.go|readBindingIDs":                   "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"delivery/bindinglock.go|BindingPath":                  "the path RemoveBinding deletes through (names the file, reads nothing)",
	"delivery/deliver.go|<package>":                        "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"delivery/deliver.go|bindingDir":                       "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"delivery/deliver.go|boundState":                       "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"delivery/plaindir.go|<package>":                       "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"delivery/plaindir.go|plainBoundState":                 "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"delivery/plaindir.go|readTerminalRecordRefused":       "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"delivery/relaunch_binding.go|WorktreeBindingIdentity": "reads through internal/bindingcache (cli#4771 slice A): owner, type and mode judged from the opened descriptors; the constants alias its names",
	"filterreport/binding.go|ReadBinding":                  "reads through internal/bindingcache (cli#4771 slice B): the trusted reader, no path read of its own (TestTrustedReadersDoNotReadByPath4771)",
	"filterreport/binding.go|ReadNearestBinding":           "reads through internal/bindingcache (cli#4771 slice B): the trusted reader, no path read of its own (TestTrustedReadersDoNotReadByPath4771)",
}

var bindingCacheNames4769 = map[string]bool{
	"BindingFileName": true, "bindingFileName": true, "PlainDirCacheName": true, "plainDirCacheName": true,
	"readBindingAt": true, "readTrustedPlainBinding": true, "readBindingRegular": true, "plainBindingReader": true,
}

// bindingCacheAPI4771 is the trusted reader's own API (internal/bindingcache): every caller of it is listed too, so a new reader of
// a binding cache is a deliberate entry here, whichever way it reads (cli#4771).
var bindingCacheAPI4771 = map[string]bool{"FileName": true, "PlainDirName": true, "ReadPlain": true, "ReadRegular": true, "ReadGitFile": true, "CheckPlain": true}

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
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasPrefix(rel, "internal/bindingcache/") {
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
					case *ast.SelectorExpr:
						if pkg, ok := x.X.(*ast.Ident); ok && pkg.Name == "bindingcache" && bindingCacheAPI4771[x.Sel.Name] {
							note(fnName, "bindingcache."+x.Sel.Name)
						}
					case *ast.CallExpr:
						// a method of a Reader: r.ReadPlain(...), cacheReader.ReadGitFile(...)
						if sel, ok := x.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "ReadPlain" || sel.Sel.Name == "ReadGitFile" || sel.Sel.Name == "CheckPlain") {
							note(fnName, "."+sel.Sel.Name)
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
