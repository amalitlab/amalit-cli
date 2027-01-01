//go:build !windows

package bindingcache

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// cli#4783: the code of a refusal is decided where the refusal is built, and is read off a REAL planted file, not off a
// hand-written Why. Each row plants a file, drives the reader that judges it, and reads the code of the error it returns.
func TestUntrustedCodesFromRealPlantedFiles4783(t *testing.T) {
	type drive func(t *testing.T) error
	plain := func(dirMode, fileMode os.FileMode, body string, mutate func(t *testing.T, cache string)) drive {
		return func(t *testing.T) error {
			cache := plant(t, dirMode, fileMode, body)
			if mutate != nil {
				mutate(t, cache)
			}
			t.Cleanup(func() { _ = os.Chmod(cache, 0o700) })
			_, err := Reader{}.ReadPlain(cache, FileName, true, 64)
			return err
		}
	}
	git := func(mutate func(t *testing.T, f string)) drive {
		return func(t *testing.T) error {
			f := filepath.Join(t.TempDir(), "binding")
			if err := os.WriteFile(f, []byte("x"), 0o600); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			mutate(t, f)
			_, err := Reader{}.ReadGitFile(f, 64)
			return err
		}
	}
	check := func(t *testing.T) drive {
		return func(t *testing.T) error {
			cache := plant(t, 0o700, 0o600, "x")
			_ = os.Remove(filepath.Join(cache, FileName))
			_ = syscall.Mkfifo(filepath.Join(cache, FileName), 0o600)
			return Reader{}.CheckPlain(cache, true)
		}
	}
	otherUID := func(t *testing.T) error {
		cache := plant(t, 0o700, 0o600, "x")
		_, err := Reader{UID: func() int { return os.Geteuid() + 1 }}.ReadPlain(cache, FileName, true, 64)
		return err
	}
	for name, c := range map[string]struct {
		do   drive
		code string
	}{
		"plain: loose mode": {plain(0o700, 0o666, "x", nil), "loose_mode"},
		"plain: link file": {plain(0o700, 0o600, "x", func(t *testing.T, cache string) {
			_ = os.Remove(filepath.Join(cache, FileName))
			_ = os.Symlink("/etc/hostname", filepath.Join(cache, FileName))
		}), "link"},
		"plain: link dir": {func(t *testing.T) error {
			real := plant(t, 0o700, 0o600, "x")
			link := filepath.Join(t.TempDir(), PlainDirName)
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			_, err := Reader{}.ReadPlain(link, FileName, true, 64)
			return err
		}, "link"},
		"plain: fifo": {plain(0o700, 0o600, "x", func(t *testing.T, cache string) {
			_ = os.Remove(filepath.Join(cache, FileName))
			_ = syscall.Mkfifo(filepath.Join(cache, FileName), 0o600)
		}), "not_regular"},
		"plain: a directory": {plain(0o700, 0o600, "x", func(t *testing.T, cache string) {
			_ = os.Remove(filepath.Join(cache, FileName))
			_ = os.Mkdir(filepath.Join(cache, FileName), 0o700)
		}), "not_regular"},
		"plain: oversize":        {plain(0o700, 0o600, strings.Repeat("x", 200), nil), "oversize"},
		"plain: foreign owner":   {otherUID, "foreign_owner"},
		"plain: file unopenable": {plain(0o700, 0o000, "x", nil), "open_failed"},
		"plain: dir unopenable":  {plain(0o000, 0o600, "x", nil), "open_failed"},
		// cli#4789: a regular file where the cache directory should be is what CheckPlain calls not_regular, not a link.
		"plain: a regular file where the directory should be": {func(t *testing.T) error {
			path := filepath.Join(t.TempDir(), PlainDirName)
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil { // #nosec G306 -- a fixture
				t.Fatal(err)
			}
			_, err := Reader{}.ReadPlain(path, FileName, true, 64)
			return err
		}, "not_regular"},
		"git: link":       {git(func(t *testing.T, f string) { _ = os.Remove(f); _ = os.Symlink("/etc/hostname", f) }), "link"},
		"git: fifo":       {git(func(t *testing.T, f string) { _ = os.Remove(f); _ = syscall.Mkfifo(f, 0o600) }), "not_regular"},
		"git: loose mode": {git(func(t *testing.T, f string) { _ = os.Chmod(f, 0o666) }), "loose_mode"},
		"check: fifo":     {check(t), "not_regular"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.code == "open_failed" && os.Geteuid() == 0 {
				t.Skip("root opens a mode-000 file or directory, so this row cannot be planted; TestOpenFailedRowsRunAsRoot4789 covers open_failed for root")
			}
			err := c.do(t)
			u, ok := IsUntrusted(err)
			if !ok {
				t.Fatalf("want an *Untrusted, got %v", err)
			}
			if got := u.Code(); got != c.code {
				t.Errorf("code %q, want %q (error: %v)", got, c.code, err)
			}
			if strings.Contains(u.Code(), "/") || strings.Contains(u.Code(), ":") {
				t.Errorf("a code names no path or errno: %q", u.Code())
			}
		})
	}
}

// cli#4783: Code() reads the kind, never the words of Why: rewording a reason must not change a code, and a kind-less
// refusal is "untrusted".
func TestUntrustedCodeDoesNotReadWhy4783(t *testing.T) {
	for _, c := range []struct {
		u    *Untrusted
		code string
	}{
		{&Untrusted{Path: "/p", Kind: KindLink, Why: "was reworded beyond recognition", FileUID: -1}, "link"},
		{&Untrusted{Path: "/p", Kind: KindLooseMode, Why: "is a symbolic link", FileUID: -1}, "loose_mode"},
		{&Untrusted{Path: "/p", Kind: KindOpenFailed, Why: "is a symbolic link or cannot be opened: EACCES", FileUID: -1}, "open_failed"},
		{&Untrusted{Path: "/p", Why: "is a symbolic link", FileUID: -1}, "untrusted"},
		{&Untrusted{Path: "/p", Why: "owner cannot be read, so it is not trusted", FileUID: -1}, "untrusted"},
	} {
		if got := c.u.Code(); got != c.code {
			t.Errorf("%+v: code %q, want %q", c.u, got, c.code)
		}
	}
}

// cli#4789: open_failed is also planted in a way root can reach, so a root CI or container run exercises it: a name longer than
// NAME_MAX fails to open for every user (ENAMETOOLONG), on the file and on the cache directory alike.
func TestOpenFailedRowsRunAsRoot4789(t *testing.T) {
	long := strings.Repeat("a", 300)
	for name, do := range map[string]func(t *testing.T) error{
		"file name too long": func(t *testing.T) error {
			_, err := Reader{}.ReadPlain(plant(t, 0o700, 0o600, "x"), long, true, 64)
			return err
		},
		"directory name too long": func(t *testing.T) error {
			_, err := Reader{}.ReadPlain(filepath.Join(t.TempDir(), long), FileName, true, 64)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := do(t)
			u, ok := IsUntrusted(err)
			if !ok {
				t.Fatalf("want an *Untrusted, got %v", err)
			}
			if u.Code() != "open_failed" {
				t.Errorf("code %q, want open_failed (error: %v)", u.Code(), err)
			}
		})
	}
}

// cli#4789: the code of an open failure covers the plain reader only. ReadGitFile and ReadRegular keep returning the bare
// *os.PathError for an open that fails other than ENOENT/ELOOP, and their callers tell the two apart (filterreport answers
// binding_unreadable, not binding_not_trusted; the host inventory answers a bad git tree, not binding_not_trusted). Giving them
// open_failed would change those answers, so this pins the difference and the doc comments name it.
func TestGitDirReadersKeepThePathErrorOnAnOpenFailure4789(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("a", 300))
	for name, read := range map[string]func() error{
		"ReadGitFile": func() error { _, err := Reader{}.ReadGitFile(long, 64); return err },
		"ReadRegular": func() error { _, err := ReadRegular(long, 64, true); return err },
	} {
		err := read()
		if _, ok := IsUntrusted(err); ok || err == nil {
			t.Errorf("%s: want a plain open error, not an *Untrusted, got %v", name, err)
		}
	}
}
