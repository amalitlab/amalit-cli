package workflowguards

// hadron-cli#4130: the GitHub org was renamed (to amalitlab, 2026-12-19). A leftover
// owner name resolves only while GitHub redirects it. The gate is
// scripts/check-old-owner.sh over every tracked file, with the exceptions and
// their reasons in scripts/old-owner-allowlist.txt, wired into CI.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The old owner is composed, never written out: this file is tracked, and the gate
// reads it too.
var (
	oldOrg4130   = "hadron" + "-memory"
	oldOwner4130 = oldOrg4130 + "/"
)

const allow4130 = "scripts/old-owner-allowlist.txt"

// tree4130 is a repository tracking one clean file and the given allowlist.
func tree4130(t *testing.T, allowlist string) string {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	track3446(t, dir, "README.md", "clean\n")
	track3446(t, dir, allow4130, allowlist)
	return dir
}

// check4130 runs the gate in dir.
func check4130(t *testing.T, dir string, env ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("bash", repoFile(t, "scripts/check-old-owner.sh"))
	cmd.Dir = dir
	cmd.Env = append(isolatedGitEnv(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("running the gate: %v", err)
		}
		return string(out), ee.ExitCode()
	}
	return string(out), 0
}

func TestOldOwnerGateRefusesEachSpelling4130(t *testing.T) {
	for name, line := range map[string]string{
		"owner/repo":  "repo: " + oldOwner4130 + "hadron-cli",
		"github url":  "see https://github.com/" + oldOwner4130 + "hadron-cli/issues/1",
		"module path": "import \"github.com/" + oldOwner4130 + "urn-lib-go\"",
		"brew tap":    "brew tap " + oldOwner4130 + "hadron-cli",
		"upper case":  "https://github.com/" + strings.ToUpper(oldOrg4130) + "/hadron-cli",
	} {
		t.Run(name, func(t *testing.T) {
			dir := tree4130(t, "# none\n")
			track3446(t, dir, "docs/with space é.md", "one\n"+line+"\nthree\n")
			out, code := check4130(t, dir)
			if code != 1 {
				t.Fatalf("exit %d, want 1:\n%s", code, out)
			}
			// The reader needs the file and the line, and what to do.
			if !strings.Contains(out, "docs/with space é.md:2:") || !strings.Contains(out, allow4130) {
				t.Errorf("the finding must name the file, the line and the allowlist:\n%s", out)
			}
		})
	}
}

// Only the owner, followed by a slash, is a hit: a header or a word that shares
// the prefix is not.
func TestOldOwnerGatePassesLookalikes4130(t *testing.T) {
	dir := tree4130(t, "# none\n")
	track3446(t, dir, "notes.md", strings.Join([]string{
		"x-" + oldOrg4130 + "-keys: a header",
		"the " + oldOrg4130 + " org, by name only",
		"amalitlab/hadron-cli",
		"",
	}, "\n"))
	if out, code := check4130(t, dir); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
}

func TestOldOwnerGateHonoursTheAllowlist4130(t *testing.T) {
	allow := strings.Join([]string{
		"# A whole tree, at any depth.",
		"docs/plans/*|",
		"",
		"# One line of one file, matched as fixed text in any case.",
		"README.md|brew untap " + strings.ToUpper(oldOwner4130) + "hadron-cli",
		"",
	}, "\n")

	t.Run("allowed", func(t *testing.T) {
		dir := tree4130(t, allow)
		track3446(t, dir, "docs/plans/deep/er/plan.md", oldOwner4130+"x\n")
		track3446(t, dir, "README.md", "brew untap "+oldOwner4130+"hadron-cli\n")
		if out, code := check4130(t, dir); code != 0 {
			t.Fatalf("exit %d, want 0:\n%s", code, out)
		}
	})

	t.Run("another line of an allowed file", func(t *testing.T) {
		dir := tree4130(t, allow)
		track3446(t, dir, "README.md", "brew untap "+oldOwner4130+"hadron-cli\nbrew tap "+oldOwner4130+"hadron-cli\n")
		out, code := check4130(t, dir)
		if code != 1 || !strings.Contains(out, "README.md:2:") || strings.Contains(out, "README.md:1:") {
			t.Fatalf("exit %d, want 1 naming README.md:2 only:\n%s", code, out)
		}
	})

	t.Run("the glob is not a prefix", func(t *testing.T) {
		dir := tree4130(t, allow)
		track3446(t, dir, "docs/plansX.md", oldOwner4130+"x\n")
		if out, code := check4130(t, dir); code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, out)
		}
	})
}

func TestOldOwnerGateJudgesTrackedFilesOnly4130(t *testing.T) {
	dir := tree4130(t, "# none\n")
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte(oldOwner4130+"x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	track3446(t, dir, "blob.bin", "\x00\x01\n"+oldOwner4130+"x\n")
	if out, code := check4130(t, dir); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
}

// A gate that could not look, or could not read its exceptions, must not pass.
func TestOldOwnerGateFailsWhenItCannotJudge4130(t *testing.T) {
	t.Run("outside a repository", func(t *testing.T) {
		if _, err := exec.LookPath("bash"); err != nil {
			t.Skip("bash not on PATH")
		}
		dir := t.TempDir()
		out, code := check4130(t, dir, "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
		if code != 2 || !strings.Contains(out, "check-old-owner") {
			t.Fatalf("exit %d, want 2 saying why:\n%s", code, out)
		}
	})
	t.Run("no allowlist", func(t *testing.T) {
		dir := tree4130(t, "")
		gitIn(t, dir, "rm", "-q", "-f", "--", allow4130)
		out, code := check4130(t, dir)
		if code != 2 || !strings.Contains(out, "is missing") {
			t.Fatalf("exit %d, want 2 saying the allowlist is missing:\n%s", code, out)
		}
	})
	t.Run("malformed entry", func(t *testing.T) {
		for _, entry := range []string{"README.md", "|text"} {
			dir := tree4130(t, "# ok\n"+entry+"\n")
			out, code := check4130(t, dir)
			if code != 2 || !strings.Contains(out, allow4130+":2") {
				t.Fatalf("entry %q: exit %d, want 2 naming line 2:\n%s", entry, code, out)
			}
		}
	})
	t.Run("git grep fails", func(t *testing.T) {
		dir := tree4130(t, "# none\n")
		if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("not an index"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, code := check4130(t, dir)
		if code != 2 {
			t.Fatalf("a broken index: exit %d, want 2:\n%s", code, out)
		}
	})
}

// The repository itself passes, judged by `go test` as well as by the CI step.
func TestOldOwnerGateRepositoryIsClean4130(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	root := repoFile(t, ".")
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Skip("not a git checkout")
	}
	if out, code := check4130(t, root); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
}

// The wiring: the CI build job runs the make target, and the target runs the script.
func TestCIRunsTheOldOwnerGate4130(t *testing.T) {
	ci, err := os.ReadFile(repoFile(t, ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ci), "run: make old-owner-check\n") {
		t.Error("ci.yml must run `make old-owner-check`")
	}
	mk, err := os.ReadFile(repoFile(t, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mk), "old-owner-check:\n\t@bash scripts/check-old-owner.sh\n") {
		t.Error("the Makefile's old-owner-check target must run scripts/check-old-owner.sh")
	}
}
