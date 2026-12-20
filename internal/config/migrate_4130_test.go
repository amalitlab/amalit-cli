package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
)

func write4130(t *testing.T, path, body string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func isolate4130(t *testing.T) (cfg, state string) {
	t.Helper()
	root := t.TempDir()
	cfg, state = filepath.Join(root, "config"), filepath.Join(root, "state")
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_STATE_HOME", state)
	return cfg, state
}

// #4130: the first amalit run copies hadron's config and state directories,
// whole, with their modes and links, and leaves hadron's as they were.
func TestMigrateCopiesHadronsDirectories4130(t *testing.T) {
	cfg, state := isolate4130(t)
	write4130(t, filepath.Join(cfg, "hadron", "config.toml"), "server = \"https://x.example\"\n", 0o600)
	write4130(t, filepath.Join(cfg, "hadron", "auth.json"), `{"x.example":"tok"}`, 0o600)
	write4130(t, filepath.Join(cfg, "hadron", "session-exit-helper"), "#!/bin/sh\n", 0o700)
	write4130(t, filepath.Join(state, "hadron", "hosts", "orca1", "hadron-host-state.json"), "{}", 0o600)
	if runtime.GOOS != "windows" {
		if err := os.Symlink("config.toml", filepath.Join(cfg, "hadron", "link")); err != nil {
			t.Fatal(err)
		}
	}

	moved, err := MigrateFromLegacy()
	if err != nil || len(moved) != 2 {
		t.Fatalf("moved %v, err %v; want both directories", moved, err)
	}
	for path, want := range map[string]string{
		filepath.Join(cfg, "amalit", "config.toml"):                                "server = \"https://x.example\"\n",
		filepath.Join(cfg, "amalit", "auth.json"):                                  `{"x.example":"tok"}`,
		filepath.Join(state, "amalit", "hosts", "orca1", "hadron-host-state.json"): "{}",
		filepath.Join(cfg, "hadron", "config.toml"):                                "server = \"https://x.example\"\n",
		filepath.Join(state, "hadron", "hosts", "orca1", "hadron-host-state.json"): "{}",
	} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Errorf("%s = %q (%v), want %q", path, got, err, want)
		}
	}
	if runtime.GOOS != "windows" {
		for path, perm := range map[string]os.FileMode{
			filepath.Join(cfg, "amalit", "auth.json"):           0o600,
			filepath.Join(cfg, "amalit", "session-exit-helper"): 0o700,
		} {
			fi, err := os.Stat(path)
			if err != nil || fi.Mode().Perm() != perm {
				t.Errorf("%s mode %v (%v), want %v", path, fi.Mode().Perm(), err, perm)
			}
		}
		// The CLI creates no symlinks (cli#2813): a link is named, not copied.
		if _, err := os.Lstat(filepath.Join(cfg, "amalit", "link")); !os.IsNotExist(err) {
			t.Errorf("the link was copied (%v), want it left out", err)
		}
		if want := []Skipped{{Path: "link", Reason: "a symlink"}}; !reflect.DeepEqual(moved[0].Skipped, want) {
			t.Errorf("Skipped = %v, want %v", moved[0].Skipped, want)
		}
	}
	// Nothing is left behind next to the copy.
	if ents := entriesBesidesLock4143(cfg); len(ents) != 2 {
		t.Errorf("config home holds %v, want hadron and amalit only", ents)
	}

	// Once amalit's directories exist, nothing is copied again, even after
	// hadron's change.
	write4130(t, filepath.Join(cfg, "hadron", "config.toml"), "changed", 0o600)
	if moved, err := MigrateFromLegacy(); err != nil || len(moved) != 0 {
		t.Fatalf("second run moved %v, err %v", moved, err)
	}
	if got, _ := os.ReadFile(filepath.Join(cfg, "amalit", "config.toml")); string(got) == "changed" {
		t.Error("a second run copied again")
	}
}

func TestMigrateWithoutHadronDoesNothing4130(t *testing.T) {
	cfg, state := isolate4130(t)
	if moved, err := MigrateFromLegacy(); err != nil || len(moved) != 0 {
		t.Fatalf("moved %v, err %v", moved, err)
	}
	for _, d := range []string{filepath.Join(cfg, "amalit"), filepath.Join(state, "amalit")} {
		if _, err := os.Lstat(d); !os.IsNotExist(err) {
			t.Errorf("%s was created (%v)", d, err)
		}
	}
}

// Agents shell out in parallel: several first runs at once make exactly one
// copy, and none of them sees half of it.
func TestMigrateConcurrentFirstRunsCopyOnce4130(t *testing.T) {
	cfg, _ := isolate4130(t)
	for i := range 50 {
		write4130(t, filepath.Join(cfg, "hadron", "d", string(rune('a'+i%26))+string(rune('a'+i/26))), "x", 0o600)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := 0
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			moved, err := MigrateFromLegacy()
			if err != nil {
				t.Error(err)
			}
			ents, rerr := os.ReadDir(filepath.Join(cfg, "amalit", "d"))
			if rerr != nil || len(ents) != 50 {
				t.Errorf("after a run, amalit holds %d of 50 files (%v)", len(ents), rerr)
			}
			mu.Lock()
			made += len(moved)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if made != 1 {
		t.Fatalf("%d runs reported the copy, want exactly 1", made)
	}
	if ents := entriesBesidesLock4143(cfg); len(ents) != 2 {
		t.Errorf("config home holds %v, want no temporary left", ents)
	}
}

// A copy that fails leaves no amalit directory, so the next run tries again
// and no command runs on an empty one.
func TestMigrateFailureLeavesNoHalfCopy4130(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	cfg, _ := isolate4130(t)
	// hadron's directory itself cannot be listed: unlike one unreadable entry
	// inside it, nothing at all could be copied, so the copy fails, after its
	// temporary directory was made.
	write4130(t, filepath.Join(cfg, "hadron", "config.toml"), "x", 0o600)
	if err := os.Chmod(filepath.Join(cfg, "hadron"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(cfg, "hadron"), 0o700) })
	if _, err := MigrateFromLegacy(); err == nil {
		t.Fatal("want an error for an unreadable hadron directory")
	}
	if ents := entriesBesidesLock4143(cfg); len(ents) != 1 {
		t.Errorf("config home holds %v, want hadron's only", ents)
	}
}

// A ~/.config/hadron that is itself a symlink (a dotfiles checkout) is copied
// through the link, not as an empty directory: filepath.WalkDir does not
// descend into a symlinked root.
func TestMigrateFollowsASymlinkedHadronDirectory4130(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	cfg, _ := isolate4130(t)
	real := filepath.Join(t.TempDir(), "dotfiles-hadron")
	write4130(t, filepath.Join(real, "config.toml"), "server = \"https://x.example\"\n", 0o600)
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(cfg, "hadron")); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateFromLegacy(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(cfg, "amalit", "config.toml"))
	if err != nil || string(got) != "server = \"https://x.example\"\n" {
		t.Fatalf("amalit/config.toml = %q (%v), want hadron's copied through the link", got, err)
	}
	if fi, err := os.Lstat(filepath.Join(cfg, "amalit")); err != nil || !fi.IsDir() {
		t.Fatalf("amalit must be a real directory, not a link: %v %v", fi, err)
	}
}

// A file this user may not read (root-owned, left by `sudo hadron`) is left
// out and named, not a reason to stop every command; the rest is copied.
func TestMigrateLeavesOutAnUnreadableFile4130(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	cfg, _ := isolate4130(t)
	write4130(t, filepath.Join(cfg, "hadron", "config.toml"), "server = \"https://x.example\"\n", 0o600)
	write4130(t, filepath.Join(cfg, "hadron", "root.lock"), "", 0o000)
	write4130(t, filepath.Join(cfg, "hadron", "sub", "keep"), "k", 0o600)
	if err := os.Mkdir(filepath.Join(cfg, "hadron", "closed"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(cfg, "hadron", "closed"), 0o700) })

	moved, err := MigrateFromLegacy()
	if err != nil || len(moved) != 1 {
		t.Fatalf("moved %v, err %v; want the config copied", moved, err)
	}
	want := map[Skipped]bool{{Path: "root.lock", Reason: "unreadable"}: true, {Path: "closed", Reason: "unreadable"}: true}
	if len(moved[0].Skipped) != len(want) {
		t.Fatalf("Skipped = %v, want %v", moved[0].Skipped, want)
	}
	for _, s := range moved[0].Skipped {
		if !want[s] {
			t.Errorf("unexpected skip %v", s)
		}
	}
	for _, p := range []string{"config.toml", filepath.Join("sub", "keep")} {
		if _, err := os.Stat(filepath.Join(cfg, "amalit", p)); err != nil {
			t.Errorf("%s not copied: %v", p, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(cfg, "amalit", "root.lock")); !os.IsNotExist(err) {
		t.Errorf("the unreadable file was copied (%v)", err)
	}
}

// entriesBesidesLock4143 lists dir's entries except the first-run copy lock
// file (#4143), which stays beside the directories it guards.
func entriesBesidesLock4143(dir string) []string {
	var out []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.Name() != "."+Name+"-migrate.lock" {
			out = append(out, e.Name())
		}
	}
	return out
}
