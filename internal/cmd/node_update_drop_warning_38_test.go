package cmd

// cli#38: `node update` warns on stderr when a write removes a "spec" or p<N>
// tag, or data.version. The write and the exit code do not change.

import (
	"encoding/json"
	"strings"
	"testing"
)

// storedNode38 is the node as the update's pre-read sees it.
func storedNode38(tags, data string) string {
	return `{"id":"n1","memoryId":"mem1","loc":"findings:flaky-ci","name":"Flaky CI","description":null,"abstract":null,
	"nodeType":"info","tags":` + tags + `,"content":"body","data":` + data + `,"seq":null,
	"createdAt":"2026-06-10T00:00:00Z","updatedAt":"2026-06-11T00:00:00Z","outgoingEdges":[],"incomingEdges":[]}`
}

// run38 runs `node update` against a node stored with tags/data and returns
// stdout, stderr, the captured requests and the error.
func run38(t *testing.T, tags, data string, args ...string) (string, string, map[string]json.RawMessage, error) {
	t.Helper()
	stored := `{"data":{"node":` + storedNode38(tags, data) + `}}`
	gql, captured := captureGraphQL(t, map[string]string{
		"ResolveUrn": resolveNodeJSON,
		"GetNode":    stored,
		"GetNodeRaw": stored,
		"UpdateNode": `{"data":{"updateNode":` + nodeJSON + `}}`,
	})
	f, out, errOut := testFactoryTTY(t, "")
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"node", "update", nodeURN}, args...), "--server", gql.URL))
	err := root.Execute()
	return out.String(), errOut.String(), captured, err
}

func warnLines38(stderr string) []string {
	var w []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "warning: ") {
			w = append(w, l)
		}
	}
	return w
}

func TestNodeUpdateWarnsWhenATagIsDropped38(t *testing.T) {
	cases := []struct {
		name   string
		stored string
		flags  []string
		want   []string // substrings, one warning each
	}{
		{"spec tag dropped", `["spec","p1","ci"]`, []string{"--tag", "p1", "--tag", "ci"}, []string{`"spec"`}},
		{"p tag dropped", `["spec","p2","ci"]`, []string{"--tag", "spec", "--tag", "ci"}, []string{`"p2"`}},
		{"each dropped tag warns once", `["spec","p0","ci"]`, []string{"--tag", "ci"}, []string{`"spec"`, `"p0"`}},
		{"p priority beyond p3 counts", `["p12"]`, []string{"--tag", "ci"}, []string{`"p12"`}},
		{"tags kept", `["spec","p1","ci"]`, []string{"--tag", "ci", "--tag", "p1", "--tag", "spec"}, nil},
		{"an ordinary tag dropped is silent", `["spec","ci"]`, []string{"--tag", "spec"}, nil},
		{"a lookalike tag is not guarded", `["pending","pr","p1x","spec-ish"]`, []string{"--tag", "x"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, stderr, captured, err := run38(t, c.stored, `null`, c.flags...)
			if err != nil {
				t.Fatalf("exit code must not change: %v", err)
			}
			got := warnLines38(stderr)
			if len(got) != len(c.want) {
				t.Fatalf("warnings = %q, want %d (%v)", got, len(c.want), c.want)
			}
			for i, w := range c.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("warning %d = %q, want it to name %s", i, got[i], w)
				}
			}
			var vars struct {
				Input map[string]any `json:"input"`
			}
			if err := json.Unmarshal(captured["UpdateNode"], &vars); err != nil {
				t.Fatalf("the write must still be sent: %v", err)
			}
			if _, ok := vars.Input["tags"]; !ok {
				t.Errorf("the write must carry the tags as given: %v", vars.Input)
			}
		})
	}
}

func TestNodeUpdateWarnsWhenDataVersionIsDropped38(t *testing.T) {
	cases := []struct {
		name   string
		stored string
		flags  []string
		warns  bool
	}{
		{"replace without version", `{"version":3,"k":1}`, []string{"--data", `{"k":2}`}, true},
		{"clear data", `{"version":3}`, []string{"--data", `null`}, true},
		{"replace keeping version", `{"version":3,"k":1}`, []string{"--data", `{"version":4}`}, false},
		{"stored data has no version", `{"k":1}`, []string{"--data", `{"k":2}`}, false},
		{"stored data is null", `null`, []string{"--data", `{"k":2}`}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, stderr, captured, err := run38(t, `["spec"]`, c.stored, c.flags...)
			if err != nil {
				t.Fatalf("exit code must not change: %v", err)
			}
			got := warnLines38(stderr)
			if c.warns && (len(got) != 1 || !strings.Contains(got[0], "data.version")) {
				t.Fatalf("want exactly one data.version warning, got %q", got)
			}
			if !c.warns && len(got) != 0 {
				t.Fatalf("want silence, got %q", got)
			}
			if _, ok := captured["UpdateNode"]; !ok {
				t.Error("the write must still be sent")
			}
		})
	}
}

func TestNodeUpdateOtherWritesStaySilent38(t *testing.T) {
	_, stderr, captured, err := run38(t, `["spec","p1"]`, `{"version":3}`, "--name", "Renamed")
	if err != nil {
		t.Fatal(err)
	}
	if got := warnLines38(stderr); len(got) != 0 {
		t.Fatalf("a rename must not warn: %q", got)
	}
	if _, ok := captured["GetNodeRaw"]; ok {
		t.Error("a write that cannot drop either field must not spend the extra read")
	}
}

func TestNodeUpdateDryRunListsTheDropWarning38(t *testing.T) {
	out, stderr, captured, err := run38(t, `["spec","ci"]`, `{"version":3}`, "--dry-run", "--tag", "ci", "--data", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := captured["UpdateNode"]; ok {
		t.Error("--dry-run must not write")
	}
	for _, w := range []string{`"spec"`, "data.version"} {
		if !strings.Contains(out, "warning: ") || !strings.Contains(out, w) {
			t.Errorf("dry-run preview lacks the %s warning:\nstdout: %s\nstderr: %s", w, out, stderr)
		}
	}
}
