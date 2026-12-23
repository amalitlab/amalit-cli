package coding

// cli#4209: the coding memory chain reads .amalit/config.json first and
// .hadron/config.json as the fallback, by the same per-level rule as chat.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"
)

func write4209(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectCodingConfigAmalitFolder4209(t *testing.T) {
	const a, h = `{"memory":"hrn:mem:acme.com:new"}`, `{"memory":"hrn:mem:acme.com:old","coding":{"memory":"hrn:mem:acme.com:oldchecks"}}`
	deep := func(root string) string {
		d := filepath.Join(root, "x", "y")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	t.Run("amalit only", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", a)
		if got := projectCodingConfigFrom(deep(root)); got.Memory != "hrn:mem:acme.com:new" || got.Err != nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("hadron only is unchanged", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".hadron/config.json", h)
		if got := projectCodingConfigFrom(deep(root)); got.Memory != "hrn:mem:acme.com:old" || got.CodingMemory != "hrn:mem:acme.com:oldchecks" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("both at one level: .amalit wins whole-file", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", a)
		write4209(t, root, ".hadron/config.json", h)
		got := projectCodingConfigFrom(deep(root))
		if got.Memory != "hrn:mem:acme.com:new" || got.CodingMemory != "" {
			t.Errorf("a key merged from .hadron: %+v", got)
		}
	})
	t.Run("the nearest level wins", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", a)
		write4209(t, root, "x/.hadron/config.json", h)
		if got := projectCodingConfigFrom(deep(root)); got.Memory != "hrn:mem:acme.com:old" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("malformed .amalit does not fall through", func(t *testing.T) {
		root := t.TempDir()
		write4209(t, root, ".amalit/config.json", "{not json")
		write4209(t, root, ".hadron/config.json", h)
		got := projectCodingConfigFrom(deep(root))
		if got.Err == nil || got.Memory != "" || filepath.Base(filepath.Dir(got.Path)) != ".amalit" {
			t.Errorf("%+v", got)
		}
	})
}

// Coding half of the unreadable-file rule: a config file that exists but cannot be read is
// walked past — to the other folder at its level, then to an ancestor — and is
// never used as an answer. (config.json as a directory: unreadable for root too.)
func TestProjectCodingConfigWalksPastUnreadable4209(t *testing.T) {
	const h = `{"memory":"hrn:mem:acme.com:old"}`
	t.Run("to the other folder at the same level", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".amalit", "config.json"), 0o755); err != nil {
			t.Fatal(err)
		}
		write4209(t, root, ".hadron/config.json", h)
		got := projectCodingConfigFrom(root)
		if got.Memory != "hrn:mem:acme.com:old" || got.Err != nil || filepath.Base(filepath.Dir(got.File)) != ".hadron" {
			t.Errorf("%+v", got)
		}
	})
	t.Run("to an ancestor", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "x", ".amalit", "config.json"), 0o755); err != nil {
			t.Fatal(err)
		}
		write4209(t, root, ".amalit/config.json", `{"memory":"hrn:mem:acme.com:anc"}`)
		got := projectCodingConfigFrom(filepath.Join(root, "x"))
		if got.Memory != "hrn:mem:acme.com:anc" || got.Err != nil {
			t.Errorf("%+v", got)
		}
	})
	t.Run("nothing readable is absent, not an error", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".amalit", "config.json"), 0o755); err != nil {
			t.Fatal(err)
		}
		got := projectCodingConfigFrom(root)
		if got.Memory != "" || got.Err != nil || got.File != "" {
			t.Errorf("%+v", got)
		}
	})
}

// The route-model error names the folder that answered (configFileLabel is fed
// cfg.File, not a constant).
func TestResolveRouteModelNamesTheAnsweringFolder4209(t *testing.T) {
	for folder, want := range map[string]string{".hadron": ".hadron/config.json", ".amalit": ".amalit/config.json"} {
		t.Run(folder, func(t *testing.T) {
			root := t.TempDir()
			write4209(t, root, folder+"/config.json", `{"preflightRouteModel":"bogus"}`)
			t.Chdir(root)
			cmd := &cobra.Command{}
			var v string
			addRouteModelFlag(cmd, &v)
			_, err := resolveRouteModel(cmd, "")
			if err == nil || !strings.Contains(err.Error(), "in "+want) {
				t.Errorf("err = %v, want it to name %s", err, want)
			}
		})
	}
}

// The unresolved-memory line names both folders, so a .hadron/ repo is not told
// only about .amalit/.
func TestUnresolvedMemoryErrorNamesBothFolders4209(t *testing.T) {
	msg := unresolvedMemoryError("", nil).Error()
	if !strings.Contains(msg, "in .amalit/config.json or .hadron/config.json, no configured") {
		t.Errorf("tried line = %q", msg)
	}
}

// A config file that exists but cannot be read is walked past, and the refusal
// that follows says it was never searched instead of naming it as if it had
// been (cli#4381). The unreadable file is a directory in the file's place.
func TestUnresolvedMemoryNamesUnreadableFiles4381(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, ".amalit", "config.json")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	got := projectCodingConfigFrom(root)
	if len(got.Skipped) != 1 || got.Skipped[0] != bad {
		t.Fatalf("Skipped = %v, want [%s]", got.Skipped, bad)
	}
	msg := unresolvedMemoryError("", got.Skipped).Error()
	if !strings.Contains(msg, "unreadable, so not searched: "+bad) {
		t.Errorf("error does not name the skipped file: %q", msg)
	}
	if strings.Contains(unresolvedMemoryError("", nil).Error(), "unreadable") {
		t.Error("an error with nothing skipped mentions unreadable files")
	}
}

// The skipped list reaches the refusal on every branch that ends in it, through
// resolveCodingMemory and a project config that really skipped a file with a
// control character in its path (cli#4381): the clause is there, and the raw
// escape is not.
func TestResolveCodingMemoryReportsSkippedFilesOnEveryRefusal4381(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, "\x1b[31mred", ".amalit", "config.json")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Skipf("filesystem refuses the name: %v", err)
	}
	dir := filepath.Dir(filepath.Dir(bad))
	proj := projectCodingConfigFrom(dir)
	if len(proj.Skipped) != 1 {
		t.Fatalf("Skipped = %v", proj.Skipped)
	}
	branches := map[string]func(*memorySources){
		"no remote": func(*memorySources) {},
		"no client": func(s *memorySources) {
			s.repoName = func(context.Context) string { return "r" }
			s.clientFor = func() (graphql.Client, error) { return nil, errors.New("signed out") }
		},
		"lookup failed": func(s *memorySources) {
			s.repoName = func(context.Context) string { return "r" }
			s.clientFor = func() (graphql.Client, error) { return nil, nil }
			s.lookup = func(context.Context, graphql.Client, string) ([]string, error) { return nil, errors.New("down") }
		},
		"zero matches": func(s *memorySources) {
			s.repoName = func(context.Context) string { return "r" }
			s.clientFor = func() (graphql.Client, error) { return nil, nil }
			s.lookup = func(context.Context, graphql.Client, string) ([]string, error) { return nil, nil }
		},
	}
	for name, set := range branches {
		t.Run(name, func(t *testing.T) {
			src := stubSources()
			src.project = func() projectCodingConfig { return proj }
			set(&src)
			_, err := resolveCodingMemory(context.Background(), src, "")
			if err == nil {
				t.Fatal("expected a refusal")
			}
			msg := err.Error()
			if !strings.Contains(msg, "unreadable, so not searched: ") || !strings.Contains(msg, "red") {
				t.Errorf("refusal lacks the skipped clause: %q", msg)
			}
			if strings.ContainsRune(msg, 0x1b) {
				t.Errorf("an escape reached the message: %q", msg)
			}
		})
	}
}
