package repoconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, root, rel string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLevelOrdersAmalitFirstAndSkipsAbsent(t *testing.T) {
	root := t.TempDir()
	if got := Level(root); len(got) != 0 {
		t.Fatalf("empty dir: %v", got)
	}
	put(t, root, ".hadron/config.json")
	put(t, root, ".hadron/README.md") // not a config
	if got := Level(root); len(got) != 1 || filepath.Base(filepath.Dir(got[0].Path)) != ".hadron" {
		t.Fatalf("hadron only: %v", got)
	}
	put(t, root, ".amalit/config.json")
	got := Level(root)
	if len(got) != 2 || filepath.Base(filepath.Dir(got[0].Path)) != ".amalit" || filepath.Base(filepath.Dir(got[1].Path)) != ".hadron" {
		t.Fatalf("both: %v", got)
	}
}

func TestLevelReportsAnUnreadableFileAndWalkStopsWhenAsked(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".amalit", "config.json"), 0o755); err != nil { // a directory where the file should be
		t.Fatal(err)
	}
	got := Level(root)
	if len(got) != 1 || got[0].ReadErr == nil || got[0].Raw != nil {
		t.Fatalf("%v", got)
	}
	put(t, root, "a/.hadron/config.json")
	var seen int
	Walk(filepath.Join(root, "a", "b"), func([]Candidate) bool { seen++; return false })
	if seen != 2 {
		t.Errorf("visited %d levels, want the two that have a config", seen)
	}
	seen = 0
	Walk(filepath.Join(root, "a", "b"), func([]Candidate) bool { seen++; return true })
	if seen != 1 {
		t.Errorf("did not stop: %d", seen)
	}
}
