package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// #4143 item 1 (security F4): a first run killed while copying leaves a
// .amalit-migrate-* directory with credential files inside. The next first run
// removes it before it copies, succeeds, and leaves none.
func TestMigrateRemovesAStaleTempDirectory4143(t *testing.T) {
	cfg, _ := isolate4130(t)
	write4130(t, filepath.Join(cfg, "hadron", "auth.json"), `{"x.example":"tok"}`, 0o600)
	stale := filepath.Join(cfg, ".amalit-migrate-dead")
	write4130(t, filepath.Join(stale, "auth.json"), `{"x.example":"old"}`, 0o600)

	moved, err := MigrateFromLegacy()
	if err != nil || len(moved) != 1 {
		t.Fatalf("moved %v, err %v; want the config copy to succeed", moved, err)
	}
	if got, err := os.ReadFile(filepath.Join(cfg, "amalit", "auth.json")); err != nil || string(got) != `{"x.example":"tok"}` {
		t.Fatalf("amalit's auth.json = %q (%v), want hadron's", got, err)
	}
	left, _ := filepath.Glob(filepath.Join(cfg, ".amalit-migrate-*"))
	if len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// The temporary directory is made 0700 whatever the umask: it holds credential
// files while the copy runs.
func TestMigrateTempDirectoryIs0700_4143(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	dir, err := makeMigrateTemp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v (%v), want 0700", fi.Mode().Perm(), err)
	}
}

// #4143 item 1, the builder condition: a stale directory is removed only
// while the copy lock is held, so one a live first run is filling is never
// taken from under it.
func TestMigrateDoesNotRemoveADirectoryALiveRunHolds4143(t *testing.T) {
	cfg, _ := isolate4130(t)
	write4130(t, filepath.Join(cfg, "hadron", "auth.json"), "tok", 0o600)
	parent := cfg
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := lockMigrate(parent)
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(parent, ".amalit-migrate-live")
	write4130(t, filepath.Join(live, "auth.json"), "half", 0o600)
	done := make(chan error, 1)
	go func() { _, err := MigrateFromLegacy(); done <- err }()
	time.Sleep(200 * time.Millisecond) // long enough for the run to reach the lock
	select {
	case err := <-done:
		t.Fatalf("a run finished while another held the copy lock (err %v)", err)
	default:
	}
	if _, err := os.Stat(filepath.Join(live, "auth.json")); err != nil {
		t.Fatalf("the live run's directory was touched: %v", err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// #4143 item 7 (local F1): an amalit directory that already exists is never
// copied over, nor added to, and hadron's directory is not even read: a rename
// onto an existing non-empty directory fails by itself, so the outcome alone
// cannot tell a skipped copy from a lost rename; an unreadable hadron
// directory can (the copy would fail, and the command would not run).
func TestMigrateLeavesAnExistingAmalitDirectory4143(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	cfg, _ := isolate4130(t)
	write4130(t, filepath.Join(cfg, "hadron", "config.toml"), "from hadron", 0o600)
	write4130(t, filepath.Join(cfg, "amalit", "config.toml"), "mine", 0o600)
	if err := os.Chmod(filepath.Join(cfg, "hadron"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(cfg, "hadron"), 0o700) })

	if _, err := MigrateFromLegacy(); err != nil {
		t.Fatalf("a run with amalit's directory in place must not copy: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(cfg, "amalit", "config.toml")); string(got) != "mine" {
		t.Errorf("config.toml = %q, want it untouched", got)
	}
}

// An existing amalit directory that is empty is left alone too: a rename would
// replace it.
func TestMigrateLeavesAnEmptyAmalitDirectory4143(t *testing.T) {
	cfg, _ := isolate4130(t)
	write4130(t, filepath.Join(cfg, "hadron", "auth.json"), "hadron token", 0o600)
	if err := os.MkdirAll(filepath.Join(cfg, "amalit"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateFromLegacy(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "amalit", "auth.json")); !os.IsNotExist(err) {
		t.Errorf("auth.json was copied into an existing amalit directory (%v)", err)
	}
}
