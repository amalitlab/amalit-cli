//go:build !windows

package bindingcache

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// cli#4795 item 1: the words of an open refusal are ONE fixed phrase per kind, from one table, that names the kind and nothing
// else: no errno text, no file content, no fragment of the directory the file was planted in. Each row plants the file for real,
// and asserts the exact phrase and the exact Error() text (path first, as it has always been).
func TestOpenRefusalWordsAreOneFixedPhrasePerKind4795(t *testing.T) {
	long := strings.Repeat("a", 300)
	for _, c := range []struct {
		name  string
		do    func(t *testing.T) (string, error) // the path the reader names and its answer
		kind  Kind
		words string
	}{
		{"a link where the cache directory should be", func(t *testing.T) (string, error) {
			root := t.TempDir()
			target := filepath.Join(root, "elsewhere")
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			cache := filepath.Join(root, PlainDirName)
			if err := os.Symlink(target, cache); err != nil {
				t.Fatal(err)
			}
			_, err := Reader{}.ReadPlain(cache, FileName, true, 64)
			return cache, err
		}, KindLink, "is a symbolic link"},
		{"a link where the binding file should be", func(t *testing.T) (string, error) {
			cache := plant(t, 0o700, 0o600, "x")
			f := filepath.Join(cache, FileName)
			if err := os.Remove(f); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(cache, "nowhere"), f); err != nil {
				t.Fatal(err)
			}
			_, err := Reader{}.ReadPlain(cache, FileName, true, 64)
			return f, err
		}, KindLink, "is a symbolic link"},
		{"a regular file where the cache directory should be", func(t *testing.T) (string, error) {
			root := t.TempDir()
			cache := filepath.Join(root, PlainDirName)
			if err := os.WriteFile(cache, []byte("secret-content"), 0o600); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			_, err := Reader{}.ReadPlain(cache, FileName, true, 64)
			return cache, err
		}, KindNotRegular, "is not a directory"},
		{"a name that cannot be opened", func(t *testing.T) (string, error) {
			cache := plant(t, 0o700, 0o600, "x")
			_, err := Reader{}.ReadPlain(cache, long, true, 64)
			return filepath.Join(cache, long), err
		}, KindOpenFailed, "could not be opened"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path, err := c.do(t)
			u, ok := IsUntrusted(err)
			if !ok {
				t.Fatalf("want an *Untrusted, got %v", err)
			}
			if u.Kind != c.kind {
				t.Errorf("kind %q, want %q", u.Kind, c.kind)
			}
			if u.Why != c.words {
				t.Errorf("Why %q, want exactly %q", u.Why, c.words)
			}
			if got, want := u.Error(), path+" "+c.words; got != want {
				t.Errorf("Error() %q, want %q", got, want)
			}
			// (the phrase of a not-a-directory refusal is itself "is not a directory"; the errno tail it used to carry had a colon)
			for _, leak := range []string{":", "permission denied", "file name too long", "too many levels", "secret-content", "errno", os.TempDir()} {
				if strings.Contains(u.Why, leak) {
					t.Errorf("Why %q must not carry %q", u.Why, leak)
				}
			}
		})
	}
}

// cli#4795 item 2: an ENOTDIR whose look fails keeps the label it had before #4790, "link" (most likely a link swapped in between
// the open and the look; the label is only a label and the read is refused either way). The look is forced to fail here.
func TestAFailedLookAfterENOTDIRKeepsTheLinkLabel4795(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, PlainDirName)
	if err := os.WriteFile(cache, []byte("x"), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	orig := fstatat
	t.Cleanup(func() { fstatat = orig })
	fstatat = func(int, string, *unix.Stat_t, int) error { return unix.EIO }
	_, err := Reader{}.ReadPlain(cache, FileName, true, 64)
	u, ok := IsUntrusted(err)
	if !ok {
		t.Fatalf("a failed look is still a refusal, not an open: %v", err)
	}
	if u.Kind != KindLink || u.Code() != "link" {
		t.Errorf("kind %q code %q, want link when the look fails", u.Kind, u.Code())
	}
	// cli#4801 item 2: nothing confirmed a link, so the words do not say one; the exact phrase, from the same table.
	if want := "could not be read as a directory"; u.Why != want || strings.Contains(u.Why, "symbolic") {
		t.Errorf("a failed look says %q, want exactly %q", u.Why, want)
	}
	// With a working look the same file is what it is.
	fstatat = orig
	_, err = Reader{}.ReadPlain(cache, FileName, true, 64)
	if u, ok := IsUntrusted(err); !ok || u.Code() != "not_regular" {
		t.Errorf("a regular file where the directory should be, looked at: %v", err)
	}
}

// cli#4795 item 3: an open that fails other than ENOENT/ELOOP in the git-dir readers is an *os.PathError (op and path) around the
// bare unix.Errno; neither is an *Untrusted. Both layers are asserted, so a change of either fails here.
func TestGitDirReadersAnswerAPathErrorAroundTheErrno4795(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("a", 300))
	for name, read := range map[string]func() error{
		"ReadGitFile": func() error { _, err := Reader{}.ReadGitFile(long, 64); return err },
		"ReadRegular": func() error { _, err := ReadRegular(long, 64, true); return err },
	} {
		t.Run(name, func(t *testing.T) {
			err := read()
			if _, ok := IsUntrusted(err); ok {
				t.Fatalf("not an *Untrusted: %v", err)
			}
			var pe *os.PathError
			if !errors.As(err, &pe) {
				t.Fatalf("want an *os.PathError, got %T: %v", err, err)
			}
			if pe.Op != "open" || pe.Path != long {
				t.Errorf("op %q path %q, want open and the path", pe.Op, pe.Path)
			}
			if en, ok := pe.Err.(unix.Errno); !ok || en != unix.ENAMETOOLONG { //nolint:errorlint // asserting the bare Errno is the point
				t.Errorf("the wrapped error is %T %v, want the bare unix.ENAMETOOLONG", pe.Err, pe.Err)
			}
		})
	}
}

// cli#4801 item 1: every Kind constant in the package is either answered by the open path (a row in openWords) or named here as one
// the open path never answers. The constants are read from the source, so a new Kind that is neither fails this test.
func TestEveryKindIsWordedOrNamedNotOpenPath4801(t *testing.T) {
	notOpenPath := map[Kind]bool{KindForeignOwner: true, KindLooseMode: true, KindOversize: true}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "bindingcache.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, sp := range gd.Specs {
			vs := sp.(*ast.ValueSpec)
			if id, ok := vs.Type.(*ast.Ident); ok && id.Name == "Kind" {
				for i := range vs.Names {
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok {
						kinds = append(kinds, strings.Trim(lit.Value, `"`))
					}
				}
			}
		}
	}
	if len(kinds) < 6 {
		t.Fatalf("read only %d Kind constants from bindingcache.go: %v", len(kinds), kinds)
	}
	for _, k := range kinds {
		worded := false
		for c, w := range openWords {
			if string(c.kind) == k {
				worded = true
				if strings.TrimSpace(w) == "" {
					t.Errorf("kind %q has an empty phrase", k)
				}
			}
		}
		if !worded && !notOpenPath[Kind(k)] {
			t.Errorf("kind %q has no row in openWords and is not listed as a kind the open path never answers", k)
		}
		if worded && notOpenPath[Kind(k)] {
			t.Errorf("kind %q is listed as never answered by the open path, yet has words", k)
		}
	}
}

// cli#4801: whatever errno an open fails with, the words are the row of the kind answered (or the failed-look row), never the
// fallback's for a kind that has a row of its own; and the fallback itself (a kind with no row) is pinned.
func TestOpenUntrustedWordsMatchTheKindAnswered4801(t *testing.T) {
	for _, en := range []unix.Errno{unix.ELOOP, unix.ENOTDIR, unix.EACCES, unix.EIO, unix.EMFILE, unix.ENAMETOOLONG, unix.ENOMEM} {
		err := openUntrusted(-1, "x", "/p/x", en)
		u, ok := IsUntrusted(err)
		if !ok {
			t.Fatalf("%v: not an Untrusted: %v", en, err)
		}
		if u.Why != openWords[openCase{kind: u.Kind}] && u.Why != openWords[openCase{kind: u.Kind, lookFail: true}] {
			t.Errorf("%v: kind %q with words %q, which are no row of that kind", en, u.Kind, u.Why)
		}
	}
	orig := openWords[openCase{kind: KindLink}]
	delete(openWords, openCase{kind: KindLink})
	t.Cleanup(func() { openWords[openCase{kind: KindLink}] = orig })
	u, _ := IsUntrusted(openUntrusted(-1, "x", "/p/x", unix.ELOOP))
	if u == nil || u.Why != "could not be opened" {
		t.Errorf("a kind without words says %v, want the fixed fallback phrase", u)
	}
}
