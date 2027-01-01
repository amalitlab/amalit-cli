//go:build !windows

package team

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// setEuid4765 makes the cache's owner check compare with uid, for the test (cli#4765: the seam is unexported, so no caller outside
// this package can change whose cache is trusted).
func setEuid4765(t *testing.T, uid int) {
	t.Helper()
	prev := cacheEuid
	cacheEuid = func() int { return uid }
	t.Cleanup(func() { cacheEuid = prev })
}

// countReads4765 counts the calls of the descriptor reader for the test's duration.
func countReads4765(t *testing.T) *int {
	t.Helper()
	n := 0
	prev := plainBindingReader
	plainBindingReader = func(dir string, strict bool) ([]byte, error) { n++; return prev(dir, strict) }
	t.Cleanup(func() { plainBindingReader = prev })
	return &n
}

// The wiring is pinned, not the helper alone: each reader of a plain directory's binding reaches the descriptor reader (a plain
// os.ReadFile after the path check would leave the helper's own tests green). Conditions 1 and 2 of the gate.
func TestEveryReaderOfAPlainBindingGoesThroughTheDescriptorReader4765(t *testing.T) {
	ctx := context.Background()
	sites := map[string]func(t *testing.T){
		"readBindingFile":    func(t *testing.T) { _, _, _ = readBindingFile(ctx) },
		"readBindingForBind": func(t *testing.T) { _, _, _ = readBindingForBind(ctx) },
		"piiBinding":         func(t *testing.T) { piiBinding(ctx) },
		"hook":               func(t *testing.T) { handleHookEvent(ctx, []byte(`{"hook_event_name":"Stop"}`)) },
		"bindingWorkerName": func(t *testing.T) {
			wd, _ := os.Getwd()
			_ = bindingWorkerName(filepath.Join(wd, PlainDirCacheName))
		},
	}
	for name, site := range sites {
		t.Run(name, func(t *testing.T) {
			dir := plainDir1391(t)
			plantCache4763(t, dir, 0o700, 0o600)
			n := countReads4765(t)
			site(t)
			if *n == 0 {
				t.Errorf("%s read a plain directory's binding without the descriptor reader", name)
			}
		})
	}
}

// The untrusted cache is refused on every one of those reads as it was in the first place: the descriptor reader judges it, so no
// caller sees the planted worker.
func TestTheDescriptorReaderRefusesAnUntrustedCacheAtEverySite4765(t *testing.T) {
	ctx := context.Background()
	dir := plainDir1391(t)
	plantCache4763(t, dir, 0o700, 0o660)
	if b, _, err := readBindingFile(ctx); err == nil || b != nil {
		t.Errorf("readBindingFile must refuse a group-writable binding: %+v %v", b, err)
	}
	if _, _, got := piiBinding(ctx); got != nil {
		t.Errorf("piiBinding must not see the planted worker: %+v", got)
	}
	if name := bindingWorkerName(filepath.Join(dir, PlainDirCacheName)); name != "unbound" {
		t.Errorf("the reset report must not name the planted worker, got %q", name)
	}
}

// The descriptor judge's own rows: others-write alone, and the type of what it opened (a directory, a FIFO).
func TestDescriptorJudgeRows4765(t *testing.T) {
	cases := map[string]struct {
		plant func(t *testing.T, dir string)
		want  string
	}{
		"directory writable by others only": {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o702, 0o600) }, "written by group or others"},
		"file writable by others only":      {func(t *testing.T, dir string) { plantCache4763(t, dir, 0o700, 0o602) }, "written by group or others"},
		"a directory at the binding path": {func(t *testing.T, dir string) {
			cache := plantCache4763(t, dir, 0o700, 0o600)
			_ = os.Remove(filepath.Join(cache, BindingFileName))
			if err := os.Mkdir(filepath.Join(cache, BindingFileName), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
		"a FIFO at the binding path": {func(t *testing.T, dir string) {
			cache := plantCache4763(t, dir, 0o700, 0o600)
			_ = os.Remove(filepath.Join(cache, BindingFileName))
			if err := syscall.Mkfifo(filepath.Join(cache, BindingFileName), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			c.plant(t, dir)
			done := make(chan error, 1)
			go func() { _, err := readTrustedPlainBinding(filepath.Join(dir, PlainDirCacheName), true); done <- err }()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("want a refusal naming %q, got %v", c.want, err)
				}
			case <-time.After(5 * time.Second): // a regression must fail fast and never hang CI
				t.Fatal("the read waited: a FIFO must be refused, not opened blocking")
			}
		})
	}
	// The flag does not change a regular file's read: the strict control, and the non-strict read of a mode a bind repairs.
	dir := t.TempDir()
	plantCache4763(t, dir, 0o700, 0o600)
	if data, err := readTrustedPlainBinding(filepath.Join(dir, PlainDirCacheName), true); err != nil || string(data) != plantedBinding4763 {
		t.Errorf("a regular file is read exactly as before: %q %v", data, err)
	}
	dir = t.TempDir()
	plantCache4763(t, dir, 0o700, 0o660)
	if _, err := readTrustedPlainBinding(filepath.Join(dir, PlainDirCacheName), true); err == nil {
		t.Error("strict must refuse a group-writable file")
	}
	if data, err := readTrustedPlainBinding(filepath.Join(dir, PlainDirCacheName), false); err != nil || string(data) != plantedBinding4763 {
		t.Errorf("a bind's (non-strict) read accepts a mode it repairs: %q %v", data, err)
	}
}

// A FIFO swapped in AFTER the path check is the descriptor reader's to refuse: the path judge alone would not see it.
func TestTheFifoSwappedInAfterThePathCheckIsRefusedNotWaitedOn4765(t *testing.T) {
	dir := t.TempDir()
	cache := plantCache4763(t, dir, 0o700, 0o600)
	if err := checkPlainCacheTrust(cache, true); err != nil {
		t.Fatalf("the path check passes first: %v", err)
	}
	_ = os.Remove(filepath.Join(cache, BindingFileName))
	if err := syscall.Mkfifo(filepath.Join(cache, BindingFileName), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readTrustedPlainBinding(cache, true); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a FIFO must be refused")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited on a FIFO")
	}
}

// The path judge's own mode check (the descriptor judge repeats it, so only a direct call sees it).
func TestPathJudgeModeCheck4765(t *testing.T) {
	dir := t.TempDir()
	cache := plantCache4763(t, dir, 0o770, 0o600)
	if err := checkPlainCacheTrust(cache, true); err == nil || !strings.Contains(err.Error(), "written by group or others") {
		t.Errorf("strict: a group-writable directory is refused: %v", err)
	}
	if err := checkPlainCacheTrust(cache, false); err != nil {
		t.Errorf("not strict (a bind): a mode it repairs is not a refusal: %v", err)
	}
	// Others-write alone, on the directory and on the file (the group bit is not what refuses).
	for name, modes := range map[string][2]os.FileMode{"directory": {0o702, 0o600}, "file": {0o700, 0o602}} {
		d := t.TempDir()
		c := plantCache4763(t, d, modes[0], modes[1])
		if err := checkPlainCacheTrust(c, true); err == nil || !strings.Contains(err.Error(), "written by group or others") {
			t.Errorf("strict: a %s writable by others only is refused: %v", name, err)
		}
	}
}

// The bind's read is non-strict: over a cache of the caller's own whose directory and binding file are group-writable, the bind
// reads the binding (it is what start and resume replace; the write then tightens the modes). A strict read there would refuse the bind
// (LOCAL F2, BLIND F1, SECURITY F1).
func TestBindReadOfARepairableCacheIsNonStrict4765(t *testing.T) {
	ctx := context.Background()
	dir := plainDir1391(t)
	plantCache4763(t, dir, 0o770, 0o660)
	b, plain, err := readBindingForBind(ctx)
	if err != nil || !plain || b == nil || b.SessionID != "sess-planted" {
		t.Fatalf("the bind reads a cache whose modes it can repair: %+v plain=%v %v", b, plain, err)
	}
	// A link or another owner is still refused at a bind.
	setEuid4765(t, os.Geteuid()+1)
	if _, _, err := readBindingForBind(ctx); err == nil {
		t.Error("a bind must still refuse another user's cache")
	}
}

// The reset report names a worktree by its cache only when the cache is trusted (it reads another worktree's cache for a label).
func TestWorktreeBindingDirJudgesAPlainCache4765(t *testing.T) {
	trusted := t.TempDir()
	plantCache4763(t, trusted, 0o700, 0o600)
	if _, ok := worktreeBindingDir(trusted); !ok {
		t.Error("a trusted plain cache is a binding dir")
	}
	loose := t.TempDir()
	plantCache4763(t, loose, 0o770, 0o600)
	if dir, ok := worktreeBindingDir(loose); ok {
		t.Errorf("a group-writable plain cache must not be read for the report, got %s", dir)
	}
	foreign := t.TempDir()
	plantCache4763(t, foreign, 0o700, 0o600)
	setEuid4765(t, os.Geteuid()+1)
	if _, ok := worktreeBindingDir(foreign); ok {
		t.Error("another user's plain cache must not be read for the report")
	}
}

// No code outside the wrapper reads the binding cache by path (gate condition 4): readBindingAt only from readBindingIn and from
// the worktree branch of cacheHandle.readBinding; and no os.ReadFile whose argument names the binding file.
func TestBindingCacheIsOnlyReadThroughTheTrustedReader4765(t *testing.T) {
	allowed := map[string]bool{"readBindingIn": true, "readBinding": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					if fun.Name == "readBindingAt" && !allowed[fn.Name.Name] {
						t.Errorf("%s: %s reads the binding by path (readBindingAt); use readBindingIn", f, fn.Name.Name)
					}
				case *ast.SelectorExpr:
					if x, ok := fun.X.(*ast.Ident); ok && x.Name == "os" && fun.Sel.Name == "ReadFile" && len(call.Args) == 1 {
						if src := exprText4765(fset, f, call.Args[0]); strings.Contains(src, "bindingFileName") && fn.Name.Name != "readBindingAt" && fn.Name.Name != "readTrustedPlainBinding" {
							t.Errorf("%s: %s reads the binding file with os.ReadFile(%s)", f, fn.Name.Name, src)
						}
					}
				}
				return true
			})
		}
	}
}

func exprText4765(fset *token.FileSet, file string, e ast.Expr) string {
	raw, err := os.ReadFile(file) // #nosec G304 -- the package's own source
	if err != nil {
		return ""
	}
	return string(raw[fset.Position(e.Pos()).Offset:fset.Position(e.End()).Offset])
}
