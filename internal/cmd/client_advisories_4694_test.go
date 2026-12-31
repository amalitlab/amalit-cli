package cmd

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// cli#4694 (Holger's QAQY = A): the CLI's own advisories are `cli.*` objects {code, text, edgeUrn: null} in the --json of a
// real `node update` (beside the server's reverse-link warnings, the client's first) and of `spec edit` (dry run and save,
// always a list). The stderr lines are unchanged and each text equals its line. This SUPERSEDES, for client advisories
// only, the cli#4606 "one filter" pin that a real update's `warnings` hold the server's warnings alone (cli#4699's test):
// the server's warnings still pass through the one filter (only the reverse-link code is in --json).

type advisory4694 struct {
	Code    string  `json:"code"`
	Text    string  `json:"text"`
	EdgeURN *string `json:"edgeUrn"`
}

func advisoriesOf4694(t *testing.T, out string) ([]advisory4694, bool) {
	t.Helper()
	var d map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	raw, ok := d["warnings"]
	if !ok {
		return nil, false
	}
	var ws []advisory4694
	if err := json.Unmarshal(raw, &ws); err != nil {
		t.Fatalf("warnings are not a list of objects: %v: %s", err, raw)
	}
	return ws, true
}

func codesOf4694(ws []advisory4694) []string {
	out := []string{}
	for _, w := range ws {
		out = append(out, w.Code)
	}
	return out
}

// The input of runReal4715 drops a template tag, a spec tag and data.version, and passes --expected-revision.
func TestRealUpdateJSONCarriesTheClientAdvisories4694(t *testing.T) {
	const tpl, guard = "cli.node.template-tags-dropped", "cli.node.guard-dropped"
	for name, c := range map[string]struct {
		extensions string
		want       []string
	}{
		"no server warning":                    {"", []string{tpl, guard, guard}},
		"a reverse-link warning of the server": {`{"warnings":[` + reverseWarning3927("updateNode") + `]}`, []string{tpl, guard, guard, reverseCode3927}},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, err := runReal4715(t, c.extensions)
			if err != nil {
				t.Fatal(err)
			}
			ws, ok := advisoriesOf4694(t, out)
			if !ok {
				t.Fatalf("no warnings key: %s", out)
			}
			if got := codesOf4694(ws); !slices.Equal(got, c.want) {
				t.Fatalf("codes = %v, want %v (client advisories first, then the server's)", got, c.want)
			}
			if strings.Contains(out, "cli.dry-run.expected-revision-unchecked") {
				t.Fatalf("the dry run's advisory reached a real update: %s", out)
			}
			// On the wire, not through the struct: a client advisory's edgeUrn is the key with a null value (cli#4741), and a
			// real update prints no dry-run plan.
			var top map[string]json.RawMessage
			if err := json.Unmarshal([]byte(out), &top); err != nil {
				t.Fatal(err)
			}
			if _, ok := top["dryRun"]; ok {
				t.Fatalf("a real update printed a dry-run plan: %s", out)
			}
			var raws []map[string]json.RawMessage
			if err := json.Unmarshal(top["warnings"], &raws); err != nil {
				t.Fatal(err)
			}
			for i, r := range raws[:3] {
				if v, ok := r["edgeUrn"]; !ok || string(v) != "null" {
					t.Errorf("client advisory %d: edgeUrn on the wire = %s (present %v), want null", i, v, ok)
				}
			}
			var lines []string
			for _, l := range warnLines38(stderr) {
				if !strings.Contains(l, reverseText3927) {
					lines = append(lines, strings.TrimPrefix(l, "warning: "))
				}
			}
			for i, w := range ws[:3] {
				if w.EdgeURN != nil {
					t.Errorf("a client advisory names no link, got %q", *w.EdgeURN)
				}
				if i >= len(lines) || w.Text != lines[i] {
					t.Errorf("advisory %d text %q is not its stderr line %q", i, w.Text, lines)
				}
			}
			if len(lines) != 3 {
				t.Errorf("stderr must keep its three advisory lines, got %q", lines)
			}
			if len(ws) == 4 && (ws[3].EdgeURN == nil || ws[3].Code != reverseCode3927) {
				t.Errorf("the server's warning keeps its code and link: %+v", ws[3])
			}
		})
	}
}

// With nothing to advise the key stays out, as it always did on a real update.
func TestRealUpdateWithNoAdvisoryHasNoWarningsKey4694(t *testing.T) {
	gql, _ := captureGraphQL(t, map[string]string{
		"AuthContext": `{"data":{"authContext":null}}`,
		"ResolveUrn":  resolveNodeJSON,
		"GetNode":     `{"data":{"node":` + storedNode38(`["spec","p1"]`, `{"version":3}`) + `}}`,
		"UpdateNode":  `{"data":{"updateNode":` + nodeJSON + `}}`,
	})
	f, out, _ := testFactoryTTY(t, "")
	root := NewRootCmd(f)
	root.SetArgs([]string{"node", "update", nodeURN, "--name", "renamed", "--json", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, ok := advisoriesOf4694(t, out.String()); ok {
		t.Fatalf("a real update with nothing to advise printed a warnings key: %s", out.String())
	}
}

func TestSpecEditJSONWarningsAreObjects4694(t *testing.T) {
	proposed := strings.Replace(placeholderBody, "{{role}}", "role", 1)
	for name, args := range map[string][]string{
		"dry run": {"--dry-run", "--json"},
		"save":    {"--force", "--json"},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, _, err := runNode(t, previewMocks(), "",
				append([]string{"spec", "edit", "msg:010:02", "-m", specMem, "--content-file", writeTemp(t, "b.md", proposed)}, args...)...)
			if err != nil {
				t.Fatal(err)
			}
			ws, ok := advisoriesOf4694(t, out)
			if !ok || len(ws) != 1 {
				t.Fatalf("want one warning object, got %v in %s", ws, out)
			}
			if ws[0].Code != "cli.node.template-tags-dropped" || ws[0].EdgeURN != nil || !strings.Contains(ws[0].Text, "{{role}}") {
				t.Errorf("warning = %+v", ws[0])
			}
			if !strings.Contains(stderr, "warning: "+ws[0].Text+"\n") {
				t.Errorf("the object's text is not its stderr line: %q", stderr)
			}
		})
	}
}

// Always a list, never null or absent, when there is nothing to advise.
func TestSpecEditJSONWarningsAreAnEmptyListWithNoAdvisory4694(t *testing.T) {
	for _, args := range [][]string{{"--dry-run", "--json"}, {"--force", "--json"}} {
		out, _, _, err := runNode(t, previewMocks(), "",
			append([]string{"spec", "edit", "msg:010:02", "-m", specMem, "--content-file", writeTemp(t, "b.md", placeholderBody+"\nmore")}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(strings.Fields(out), ""), `"warnings":[]`) {
			t.Errorf("%v: warnings must be [], got %s", args, out)
		}
	}
}
