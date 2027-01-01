//go:build !windows

package bindingcache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func plant(t *testing.T, dirMode, fileMode os.FileMode, body string) string {
	t.Helper()
	root := t.TempDir()
	cache := filepath.Join(root, PlainDirName)
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, FileName), []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(cache, FileName), fileMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cache, dirMode); err != nil {
		t.Fatal(err)
	}
	return cache
}

// within fails fast on a read that waits: a FIFO must be refused, never waited on, and CI must never hang.
func within(t *testing.T, read func() ([]byte, error)) ([]byte, error) {
	t.Helper()
	type res struct {
		b   []byte
		err error
	}
	done := make(chan res, 1)
	go func() { b, err := read(); done <- res{b, err} }()
	select {
	case r := <-done:
		return r.b, r.err
	case <-time.After(5 * time.Second):
		t.Fatal("the read waited")
		return nil, nil
	}
}

func TestReadPlainTrustedAndEveryRefusal(t *testing.T) {
	var r Reader
	read := func(cache string) ([]byte, error) {
		return within(t, func() ([]byte, error) { return r.ReadPlain(cache, FileName, true, 1<<10) })
	}
	t.Run("trusted", func(t *testing.T) {
		cache := plant(t, 0o700, 0o600, `{"a":1}`)
		if b, err := read(cache); err != nil || string(b) != `{"a":1}` {
			t.Fatalf("a cache of the caller's own is read: %q %v", b, err)
		}
	})
	t.Run("missing is not exist, at the directory and at the file", func(t *testing.T) {
		if _, err := read(filepath.Join(t.TempDir(), PlainDirName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("no cache directory is ErrNotExist: %v", err)
		}
		cache := plant(t, 0o700, 0o600, "x")
		_ = os.Remove(filepath.Join(cache, FileName))
		if _, err := read(cache); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("no file is ErrNotExist: %v", err)
		}
	})
	refused := map[string]struct {
		make func(t *testing.T) string
		why  string
	}{
		"file writable by group":  {func(t *testing.T) string { c := plant(t, 0o700, 0o660, "x"); return c }, "can be written by group or others"},
		"file writable by others": {func(t *testing.T) string { c := plant(t, 0o700, 0o602, "x"); return c }, "can be written by group or others"},
		"directory writable":      {func(t *testing.T) string { c := plant(t, 0o770, 0o600, "x"); return c }, "can be written by group or others"},
		"file is a link": {func(t *testing.T) string {
			c := plant(t, 0o700, 0o600, "x")
			_ = os.Remove(filepath.Join(c, FileName))
			_ = os.Symlink("/etc/hostname", filepath.Join(c, FileName))
			return c
		}, "symbolic link"},
		"directory is a link": {func(t *testing.T) string {
			real := plant(t, 0o700, 0o600, "x")
			root := t.TempDir()
			c := filepath.Join(root, PlainDirName)
			_ = os.Symlink(real, c)
			return c
		}, "symbolic link"},
		"file is a FIFO": {func(t *testing.T) string {
			c := plant(t, 0o700, 0o600, "x")
			_ = os.Remove(filepath.Join(c, FileName))
			if err := syscall.Mkfifo(filepath.Join(c, FileName), 0o600); err != nil {
				t.Fatal(err)
			}
			return c
		}, "not a regular file"},
		"file is a directory": {func(t *testing.T) string {
			c := plant(t, 0o700, 0o600, "x")
			_ = os.Remove(filepath.Join(c, FileName))
			_ = os.Mkdir(filepath.Join(c, FileName), 0o700)
			return c
		}, "not a regular file"},
		"file is larger than the limit": {func(t *testing.T) string { c := plant(t, 0o700, 0o600, strings.Repeat("x", 2<<10)); return c }, "larger than"},
	}
	for name, c := range refused {
		t.Run(name, func(t *testing.T) {
			_, err := read(c.make(t))
			u, ok := IsUntrusted(err)
			if !ok || !strings.Contains(err.Error(), c.why) {
				t.Errorf("want an *Untrusted naming %q, got %v", c.why, err)
			}
			if errors.Is(err, os.ErrNotExist) {
				t.Error("an untrusted file must never read as no file")
			}
			_ = u
		})
	}
	t.Run("another owner, with both uids", func(t *testing.T) {
		cache := plant(t, 0o700, 0o600, "x")
		other := Reader{UID: func() int { return os.Geteuid() + 1 }}
		_, err := within(t, func() ([]byte, error) { return other.ReadPlain(cache, FileName, true, 1<<10) })
		u, ok := IsUntrusted(err)
		if !ok || u.FileUID != os.Geteuid() || u.ReaderUID != os.Geteuid()+1 {
			t.Fatalf("an owner mismatch names both uids: %+v %v", u, err)
		}
		if !strings.Contains(err.Error(), "owned by another user (uid") || !strings.Contains(err.Error(), "read as uid") {
			t.Errorf("the message names the uids: %v", err)
		}
	})
	t.Run("non-strict accepts a mode a bind repairs, never a link or another owner", func(t *testing.T) {
		cache := plant(t, 0o770, 0o660, "x")
		if b, err := r.ReadPlain(cache, FileName, false, 1<<10); err != nil || string(b) != "x" {
			t.Errorf("non-strict reads a repairable mode: %q %v", b, err)
		}
		other := Reader{UID: func() int { return os.Geteuid() + 1 }}
		if _, err := other.ReadPlain(cache, FileName, false, 1<<10); err == nil {
			t.Error("non-strict still refuses another owner")
		}
	})
}

func TestCheckPlainMirrorsTheRead(t *testing.T) {
	var r Reader
	for name, c := range map[string]struct {
		dir, file os.FileMode
		wantErr   bool
	}{"own": {0o700, 0o600, false}, "group file": {0o700, 0o660, true}, "others dir": {0o702, 0o600, true}} {
		cache := plant(t, c.dir, c.file, "x")
		if err := r.CheckPlain(cache, true); (err != nil) != c.wantErr {
			t.Errorf("%s: strict check err=%v, want error %v", name, err, c.wantErr)
		}
		if err := r.CheckPlain(cache, false); err != nil {
			t.Errorf("%s: non-strict must not refuse a repairable mode: %v", name, err)
		}
	}
	if err := r.CheckPlain(filepath.Join(t.TempDir(), PlainDirName), true); err != nil {
		t.Errorf("a path that is not there is not judged: %v", err)
	}
}

func TestReadRegularBoundedNonBlockingAndFollowing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if _, err := ReadRegular(path, 1<<10, false); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file is ErrNotExist: %v", err)
	}
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadRegular(path, 1<<10, false); err != nil || string(b) != "hello" {
		t.Errorf("a regular file reads as before: %q %v", b, err)
	}
	if _, err := ReadRegular(path, 3, false); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("a file over the limit is refused: %v", err)
	}
	link := filepath.Join(dir, "link")
	_ = os.Symlink(path, link)
	if b, err := ReadRegular(link, 1<<10, false); err != nil || string(b) != "hello" {
		t.Errorf("a link is followed unless noFollow, as os.ReadFile did: %q %v", b, err)
	}
	if _, err := ReadRegular(link, 1<<10, true); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("noFollow refuses a link: %v", err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := within(t, func() ([]byte, error) { return ReadRegular(fifo, 1<<10, false) }); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a FIFO is refused, not waited on: %v", err)
	}
}

func TestReadGitFileJudgesTheFileItOpened(t *testing.T) {
	var r Reader
	dir := t.TempDir()
	mk := func(name string, mode os.FileMode, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil { // #nosec G306 -- a fixture
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if b, err := r.ReadGitFile(mk("ok", 0o600, "hi"), 1<<10); err != nil || string(b) != "hi" {
		t.Fatalf("a binding the caller wrote is read: %q %v", b, err)
	}
	if _, err := r.ReadGitFile(filepath.Join(dir, "none"), 1<<10); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file is ErrNotExist: %v", err)
	}
	link := filepath.Join(dir, "link")
	_ = os.Symlink(mk("target", 0o600, "x"), link)
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		path string
		why  string
	}{
		"group-writable":  {mk("g", 0o660, "x"), "can be written by group or others"},
		"others-writable": {mk("o", 0o602, "x"), "can be written by group or others"},
		"a link":          {link, "symbolic link"},
		"a FIFO":          {fifo, "not a regular file"},
		"oversize":        {mk("big", 0o600, strings.Repeat("x", 100)), "larger than"},
	} {
		_, err := within(t, func() ([]byte, error) { return r.ReadGitFile(c.path, 50) })
		if _, ok := IsUntrusted(err); !ok || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: want an *Untrusted naming %q, got %v", name, c.why, err)
		}
	}
	other := Reader{UID: func() int { return os.Geteuid() + 1 }}
	_, err := other.ReadGitFile(mk("own", 0o600, "x"), 1<<10)
	if u, ok := IsUntrusted(err); !ok || u.FileUID != os.Geteuid() || u.ReaderUID != os.Geteuid()+1 {
		t.Errorf("another owner names both uids: %+v %v", u, err)
	}
}

func TestUntrustedCodeIsFixedAndPathFree4780(t *testing.T) {
	for _, c := range []struct {
		u    *Untrusted
		code string
	}{
		{&Untrusted{Path: "/secret/a", FileUID: 1001, ReaderUID: 1000}, "foreign_owner"},
		{&Untrusted{Path: "/secret/a", Kind: KindLooseMode, Why: "can be written by group or others", FileUID: -1}, "loose_mode"},
		{&Untrusted{Path: "/secret/a", Kind: KindLink, Why: "is a symbolic link", FileUID: -1}, "link"},
		{&Untrusted{Path: "/secret/a", Kind: KindNotRegular, Why: "is not a regular file", FileUID: -1}, "not_regular"},
		{&Untrusted{Path: "/secret/a", Kind: KindOversize, Why: "is larger than 5 bytes", FileUID: -1}, "oversize"},
		{&Untrusted{Path: "/secret/a", Kind: KindOpenFailed, Why: "is a symbolic link or cannot be opened: permission denied", FileUID: -1}, "open_failed"},
		{&Untrusted{Path: "/secret/a", Why: "owner cannot be read, so it is not trusted", FileUID: -1}, "untrusted"},
	} {
		if got := c.u.Code(); got != c.code || strings.Contains(got, "/") {
			t.Errorf("%+v: code %q, want %q", c.u, got, c.code)
		}
	}
}
