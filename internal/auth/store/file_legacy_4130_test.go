package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeLegacyAuth4130(t *testing.T, dir, body string) string {
	t.Helper()
	ld := filepath.Join(dir, "hadron")
	if err := os.MkdirAll(ld, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(ld, "auth.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// #4130 (security review F1): logout removes the file token from hadron's
// auth.json too, and leaves other hosts' tokens there.
func TestFileDeleteClearsHadronsAuthFile4130(t *testing.T) {
	dir := setupConfigDir(t)
	legacy := writeLegacyAuth4130(t, dir, `{"hosts":{"h":{"token":"old"},"other":{"token":"keep"}}}`)
	if err := (File{}).Set("h", "new"); err != nil {
		t.Fatal(err)
	}
	if err := (File{}).Delete("h"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"old"`) || !strings.Contains(string(raw), `"keep"`) {
		t.Fatalf("hadron's auth.json after logout: %s", raw)
	}
	if info, _ := os.Stat(legacy); info.Mode().Perm() != 0o600 {
		t.Errorf("hadron's auth.json perms = %o, want 0600", info.Mode().Perm())
	}
}

// A token only hadron's file holds is still removed, and reported as removed.
func TestFileDeleteLegacyOnly4130(t *testing.T) {
	dir := setupConfigDir(t)
	legacy := writeLegacyAuth4130(t, dir, `{"hosts":{"h":{"token":"old"}}}`)
	if err := (File{}).Delete("h"); err != nil {
		t.Fatalf("want removed, got %v", err)
	}
	if raw, _ := os.ReadFile(legacy); strings.Contains(string(raw), "old") {
		t.Fatalf("token left: %s", raw)
	}
	if err := (File{}).Delete("h"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: want ErrNotFound, got %v", err)
	}
}

// A hadron auth.json that cannot be parsed is an error, not a silent skip: the
// token may still be in it.
func TestFileDeleteUnreadableLegacy4130(t *testing.T) {
	dir := setupConfigDir(t)
	writeLegacyAuth4130(t, dir, `{not json`)
	if err := (File{}).Set("h", "new"); err != nil {
		t.Fatal(err)
	}
	if err := (File{}).Delete("h"); err == nil {
		t.Fatal("want an error for an unparseable hadron auth.json")
	}
}
