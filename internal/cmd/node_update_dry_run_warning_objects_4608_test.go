package cmd

// cli#4608 (Holger's QAQK = A, Xenophon's re-gate on the issue): `node update --dry-run --json` prints its warnings as
// objects, the shape a real update's --json `warnings` has (code, text, edgeUrn). A dry run sends no write, so its
// warnings are the CLI's own advisories, and the CLI names them with codes in its own `cli.` namespace: the namespace
// is the contract, a server code never starts with it. The text is exactly the line a real update prints on stderr
// for the same input. A real update's --json is unchanged.

import (
	"encoding/json"
	"strings"
	"testing"
)

// run4608 runs `node update` against a node stored with tags, data and content; it returns stdout, stderr and the
// error.
func run4608(t *testing.T, tags, data, content string, args ...string) (string, string, error) {
	t.Helper()
	node := strings.Replace(storedNode38(tags, data), `"content":"body"`, `"content":`+mustJSON4608(t, content), 1)
	stored := `{"data":{"node":` + node + `}}`
	gql, _ := captureGraphQL(t, map[string]string{
		"AuthContext": `{"data":{"authContext":null}}`,
		"ResolveUrn":  resolveNodeJSON,
		"GetNode":     stored,
		"GetNodeRaw":  stored,
		"UpdateNode":  `{"data":{"updateNode":` + nodeJSON + `}}`,
	})
	f, out, errOut := testFactoryTTY(t, "")
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"node", "update", nodeURN}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func mustJSON4608(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// dryRunWarnings4608 decodes the dry run's --json `warnings`, refusing any element that is not an object with exactly
// code, text and edgeUrn (the string shape before #4608 fails here).
func dryRunWarnings4608(t *testing.T, out string) []map[string]any {
	t.Helper()
	var d struct {
		DryRun   bool              `json:"dryRun"`
		Warnings []json.RawMessage `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !d.DryRun {
		t.Fatalf("not a dry run: %s", out)
	}
	if d.Warnings == nil {
		t.Fatalf("warnings must always be a list, never null or absent: %s", out)
	}
	ws := []map[string]any{}
	for _, raw := range d.Warnings {
		var w map[string]any
		if err := json.Unmarshal(raw, &w); err != nil {
			t.Fatalf("a dry-run warning must be an object, got %s", raw)
		}
		if len(w) != 3 {
			t.Fatalf("a warning has exactly code, text, edgeUrn: %s", raw)
		}
		if v, ok := w["edgeUrn"]; !ok || v != nil {
			t.Fatalf("a client advisory names no link: edgeUrn must be null, got %s", raw)
		}
		if c, _ := w["code"].(string); !strings.HasPrefix(c, "cli.") {
			t.Fatalf("a CLI advisory's code is in the cli. namespace, never server-looking: %s", raw)
		}
		ws = append(ws, w)
	}
	return ws
}

func TestDryRunWarningsAreObjectsWithTheRealUpdatesText4608(t *testing.T) {
	cases := []struct {
		name                string
		tags, data, content string
		flags               []string
		codes               []string
	}{
		{"spec tag dropped", `["spec","p1"]`, `null`, "body", []string{"--tag", "p1"}, []string{"cli.node.guard-dropped"}},
		{"data.version dropped", `["spec"]`, `{"version":3}`, "body", []string{"--data", `{"k":1}`}, []string{"cli.node.guard-dropped"}},
		{"template tags dropped", `["spec"]`, `null`, "Hello {{name}}.", []string{"--content", "Hello Ann."}, []string{"cli.node.template-tags-dropped"}},
		{"all three kinds in order", `["spec","p2"]`, `{"version":1}`, "Hi {{who}}", []string{"--content", "Hi", "--tag", "spec", "--data", `{}`},
			[]string{"cli.node.template-tags-dropped", "cli.node.guard-dropped", "cli.node.guard-dropped"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, _, err := run4608(t, c.tags, c.data, c.content, append(c.flags, "--dry-run", "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			ws := dryRunWarnings4608(t, out)
			_, stderr, err := run4608(t, c.tags, c.data, c.content, c.flags...)
			if err != nil {
				t.Fatal(err)
			}
			real := warnLines38(stderr)
			if len(ws) != len(c.codes) || len(real) != len(c.codes) {
				t.Fatalf("dry run %v, real update %q, want %d each", ws, real, len(c.codes))
			}
			for i, w := range ws {
				if w["code"] != c.codes[i] {
					t.Errorf("warning %d code %v, want %s", i, w["code"], c.codes[i])
				}
				if "warning: "+w["text"].(string) != real[i] {
					t.Errorf("warning %d text %q is not the real update's stderr line %q", i, w["text"], real[i])
				}
			}
		})
	}
}

func TestDryRunExpectedRevisionAdvisoryIsAnObject4608(t *testing.T) {
	out, _, err := run4608(t, `["spec"]`, `null`, "body", "--name", "n", "--expected-revision", "7", "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	ws := dryRunWarnings4608(t, out)
	if len(ws) != 1 || ws[0]["code"] != "cli.dry-run.expected-revision-unchecked" ||
		ws[0]["text"] != "expected revision 7 is advisory and not validated by the server in a dry run" {
		t.Fatalf("%v", ws)
	}
}

func TestDryRunWithNoWarningPrintsAnEmptyList4608(t *testing.T) {
	out, _, err := run4608(t, `["spec"]`, `null`, "body", "--name", "n", "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if ws := dryRunWarnings4608(t, out); len(ws) != 0 {
		t.Fatalf("%v", ws)
	}
	if !strings.Contains(out, `"warnings": []`) {
		t.Fatalf("no warning renders as []: %s", out)
	}
}

// The human dry run is unchanged: one "warning: <text>" paragraph per warning, no code.
func TestHumanDryRunPrintsTheTextOnly4608(t *testing.T) {
	out, _, err := run4608(t, `["spec","p1"]`, `null`, "body", "--tag", "p1", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "\nwarning: the new tags drop the \"spec\" tag the stored node has.\n") || strings.Contains(out, "cli.") {
		t.Fatalf("%s", out)
	}
}
