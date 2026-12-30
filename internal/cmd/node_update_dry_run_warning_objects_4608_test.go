package cmd

// cli#4608: `node update --dry-run --json` prints its warnings as objects, the shape a real update's --json
// `warnings` has (code, text, edgeUrn). A dry run sends no write, so its warnings are the CLI's own advisories, and the
// CLI names them with codes in its own `cli.` namespace: the namespace is the contract, a server code never starts with
// it. For the two codes a real update also prints, the text is that update's stderr line without its "warning: "
// prefix; the expected-revision advisory is a dry run's only. A real update's --json carries the server's warnings
// only and never these advisories, which it prints on stderr (cli#4699).

import (
	"encoding/json"
	"slices"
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
			realLines := warnLines38(stderr)
			if len(ws) != len(c.codes) || len(realLines) != len(c.codes) {
				t.Fatalf("dry run %v, real update %q, want %d each", ws, realLines, len(c.codes))
			}
			for i, w := range ws {
				if w["code"] != c.codes[i] {
					t.Errorf("warning %d code %v, want %s", i, w["code"], c.codes[i])
				}
				if "warning: "+w["text"].(string) != realLines[i] {
					t.Errorf("warning %d text %q is not the real update's stderr line %q", i, w["text"], realLines[i])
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
	// dryRunWarnings4608 refuses a null or absent list, so this is the [] pin, read from the decoded JSON and not
	// from the writer's spacing.
	if ws := dryRunWarnings4608(t, out); len(ws) != 0 {
		t.Fatalf("%v", ws)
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

// A real update's --json `warnings` holds the server's warnings only, never one of the CLI's own advisories, which go to
// stderr, one "warning: " line each (cli#4699, cli#4715). The input drops a template tag, a spec tag and data.version
// (three stderr lines) and passes --expected-revision, whose advisory belongs to the dry run alone and must not appear.
// The fake server answers once with no warning (the key is left out) and once with a reverse-link warning of its own,
// which must be the only entry: the codes are compared exactly, so a leaked client code is caught whatever its prefix.
func TestRealUpdateJSONCarriesNoClientAdvisory4699(t *testing.T) {
	for name, c := range map[string]struct {
		extensions string
		want       []string
	}{
		"no server warning":     {"", nil},
		"a server warning only": {`{"warnings":[` + reverseWarning3927("updateNode") + `]}`, []string{reverseCode3927}},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, err := runReal4715(t, c.extensions)
			if err != nil {
				t.Fatal(err)
			}
			var d map[string]json.RawMessage
			if err := json.Unmarshal([]byte(out), &d); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if _, ok := d["dryRun"]; ok {
				t.Fatalf("a real update printed a dry-run plan: %s", out)
			}
			raw, ok := d["warnings"]
			if c.want == nil {
				if ok {
					t.Fatalf("no server warning, yet --json has warnings: %s", raw)
				}
			} else {
				var ws []struct {
					Code string `json:"code"`
				}
				if err := json.Unmarshal(raw, &ws); err != nil {
					t.Fatalf("warnings: %v: %s", err, raw)
				}
				got := []string{}
				for _, w := range ws {
					got = append(got, w.Code)
				}
				if !slices.Equal(got, c.want) {
					t.Fatalf("warnings codes = %v, want exactly the server's %v: %s", got, c.want, raw)
				}
			}
			for _, code := range []string{"cli.node.template-tags-dropped", "cli.node.guard-dropped", "cli.dry-run.expected-revision-unchecked"} {
				if strings.Contains(out, code) {
					t.Fatalf("client advisory %s reached stdout: %s", code, out)
				}
			}
			var advisories []string
			for _, l := range warnLines38(stderr) {
				if !strings.Contains(l, reverseText3927) {
					advisories = append(advisories, l)
				}
			}
			if len(advisories) != 3 {
				t.Fatalf("the three advisories go to stderr, one line each; got %q", advisories)
			}
		})
	}
}

// runReal4715 is run4608's real update with --json, its UpdateNode answer carrying extensions when given.
func runReal4715(t *testing.T, extensions string) (string, string, error) {
	t.Helper()
	node := strings.Replace(storedNode38(`["spec","p1"]`, `{"version":3}`), `"content":"body"`, `"content":`+mustJSON4608(t, "Hi {{who}}"), 1)
	stored := `{"data":{"node":` + node + `}}`
	update := `{"data":{"updateNode":` + nodeJSON + `}`
	if extensions != "" {
		update += `,"extensions":` + extensions
	}
	gql, _ := captureGraphQL(t, map[string]string{
		"AuthContext": `{"data":{"authContext":null}}`,
		"ResolveUrn":  resolveNodeJSON,
		"GetNode":     stored,
		"GetNodeRaw":  stored,
		"UpdateNode":  update + `}`,
	})
	f, out, errOut := testFactoryTTY(t, "")
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "update", nodeURN, "--content", "Hi", "--tag", "p1", "--data", `{}`, "--expected-revision", "3", "--json", "--server", gql.URL})
	err := root.Execute()
	return out.String(), errOut.String(), err
}

// The --dry-run paragraph of `node update --help` is pinned whole (cli#4699, cli#4715, cli#4721): it names the three
// codes and carries no change history, and any added or changed sentence fails, wherever it sits in the paragraph. Only
// that paragraph is read, so wording elsewhere in the help does not trip the pin. Normalization: the paragraph is the
// blank-line-separated block starting "--dry-run shows", with every run of whitespace (line wraps included) collapsed
// to one space, so rewrapping the help text does not fail the pin and nothing else is forgiven.
func TestNodeUpdateHelpNamesTheCodesWithoutHistory4699(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "update", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var para string
	for _, p := range strings.Split(out.String(), "\n\n") {
		if strings.HasPrefix(strings.TrimSpace(p), "--dry-run shows") {
			para = strings.Join(strings.Fields(p), " ")
		}
	}
	if para == "" {
		t.Fatalf("no --dry-run paragraph in the help:\n%s", out.String())
	}
	const want = "--dry-run shows what would change, with a diff of the content, and writes nothing. " +
		"After reading the target, it asks the server for the signed-in user's write access. " +
		"A denied caller gets exit 8 and no plan; a failed access lookup is an error. " +
		"Credentials without a user keep the existing preview. " +
		"Other server checks (a memory's schema, for example) run on the real write. " +
		"With --json its warnings are objects like a real update's, {code, text, edgeUrn}, coded " +
		"cli.node.template-tags-dropped, cli.node.guard-dropped or cli.dry-run.expected-revision-unchecked."
	if para != want {
		t.Fatalf("the --dry-run paragraph of `node update --help` changed; if the change is intended, update this pin "+
			"on purpose (it names the three codes and must carry no change history)\nwant: %q\ngot:  %q", want, para)
	}
}
