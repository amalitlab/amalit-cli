package cmd

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/upgrade"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#3434 acceptance 5 and Victor's FIT build note: `amalit upgrade`, run
// through the real root with a token in the environment, makes no Hadron
// server call, writes no file, and sends no credential with its one lookup.
func TestUpgradeSendsNothingToHadronAndWritesNothing3434(t *testing.T) {
	var lookups atomic.Int32
	release := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		for name, values := range r.Header {
			for _, v := range values {
				if strings.Contains(v, "hdr_user_test") || strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Cookie") {
					t.Errorf("the release lookup sent %s: %q", name, v)
				}
			}
		}
		_, _ = w.Write([]byte(`{"tag_name":"v0.67.0"}`))
	}))
	t.Cleanup(release.Close)
	old := upgrade.ReleaseAPIURL
	upgrade.ReleaseAPIURL = release.URL
	t.Cleanup(func() { upgrade.ReleaseAPIURL = old })

	var amalitCalls atomic.Int32
	amalit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		amalitCalls.Add(1)
		http.Error(w, "no Hadron call was expected", http.StatusTeapot)
	}))
	t.Cleanup(amalit.Close)

	for _, asJSON := range []bool{false, true} {
		f, out := testFactory(t) // HADRON_TOKEN is set; a temp config home
		home := os.Getenv("XDG_CONFIG_HOME")
		before := listFiles3434(t, home)
		var errOut strings.Builder
		f.IOStreams.ErrOut = &errOut
		args := []string{"upgrade", "--server", amalit.URL}
		if asJSON {
			args = append(args, "--json")
		}
		root := NewRootCmd(f)
		root.SetArgs(args)
		code := 0
		if err := root.Execute(); err != nil {
			code = renderError(f, err)
		}
		if code != exitcode.OK {
			t.Fatalf("exit %d; stdout %q stderr %q", code, out.String(), errOut.String())
		}
		if after := listFiles3434(t, home); strings.Join(after, "\n") != strings.Join(before, "\n") {
			t.Fatalf("files changed under the config home:\nbefore %v\nafter  %v", before, after)
		}
		if asJSON {
			var doc map[string]any
			if err := json.Unmarshal([]byte(out.String()), &doc); err != nil || doc["latestVersion"] != "0.67.0" {
				t.Fatalf("--json: %v\n%s", err, out.String())
			}
		} else if !strings.Contains(out.String(), "Latest:    0.67.0") {
			t.Fatalf("text output:\n%s", out.String())
		}
	}
	if n := amalitCalls.Load(); n != 0 {
		t.Fatalf("amalit upgrade made %d Hadron server call(s), want 0", n)
	}
	if n := lookups.Load(); n != 2 {
		t.Fatalf("release lookups = %d, want one per run", n)
	}
}

func listFiles3434(t *testing.T, dir string) []string {
	t.Helper()
	files := []string{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	return files
}

// Acceptance 9: `amalit version --help` points to `amalit upgrade`. (The
// schema-skew hint's pin is TestAppAgentProvenanceSchemaSkew1682's message.)
func TestVersionHelpPointsToUpgrade3434(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"version", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "amalit upgrade") {
		t.Fatalf("version --help does not point to amalit upgrade:\n%s", out.String())
	}
}
