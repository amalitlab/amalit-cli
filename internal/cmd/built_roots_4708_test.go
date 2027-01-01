package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
)

// cli#4708: until the LAST server has moved its org root to amalit.ai, hadronmemory.com is the only root every
// server resolves, so every address the CLI builds itself, and every address its help shows, uses it. These
// tests flip when the last server has moved (a follow-up issue then, not #4708). What the CLI ACCEPTS from a
// user or a server is not touched: the legacy-root fixtures elsewhere are acceptance coverage.

// amalitAiRoot4708 matches us.amalit.ai or amalit.ai used as an address root ("…:us.amalit.ai:…",
// "us.amalit.ai::dev", "--app amalit.ai:x"), never as a hostname: "https://us.amalit.ai/…" and
// "api-us.amalit.ai" are followed by "/" or preceded by "-" or "/", so they do not match.
var amalitAiRoot4708 = regexp.MustCompile(`(?:^|[^-./A-Za-z0-9])(?:us\.)?amalit\.ai:`)

func TestAmalitAiRootPatternMatchesRootsNotHosts4708(t *testing.T) {
	for _, root := range []string{
		"hrn:node:us.amalit.ai:dev:start-here", "ama:mem:amalit.ai:specs", "us.amalit.ai::dev::start-here",
		"--app us.amalit.ai:hadron-dev-team", "(automatic for amalit.ai:specs)",
	} {
		if !amalitAiRoot4708.MatchString(root) {
			t.Errorf("a root not matched: %q", root)
		}
	}
	for _, host := range []string{
		"https://us.amalit.ai/app/u/hrn:node:hadronmemory.com:dev:x", "https://api-us.amalit.ai", "(default https://api-us.amalit.ai)",
		"hrn:node:hadronmemory.com:dev:start-here",
	} {
		if amalitAiRoot4708.MatchString(host) {
			t.Errorf("a hostname or a hadronmemory.com address matched: %q", host)
		}
	}
}

// The role-task template is read from an address the CLI builds: it is sent under hadronmemory.com.
func TestRoleTaskTemplateRefIsBuiltUnderHadronmemory4708(t *testing.T) {
	content := "# Add a task to a role\n\n## Template\n\n```markdown\n# <Task name>\n```\n"
	resp := map[string]string{"GetNode": `{"data":{"node":{"id":"t1","loc":"tasks:add-role-task","urn":"hrn:node:hadronmemory.com:agent-team-system:tasks:add-role-task","name":"Add a task to a role","content":` + jsonText(content) + `}}}`}
	run := runRoleTask2990(t, resp, "--template")
	if run.err != nil {
		t.Fatalf("--template: %v\n%s", run.err, run.errOut)
	}
	raw, ok := run.vars["GetNode"]
	if !ok {
		t.Fatalf("no GetNode sent: %v", run.ops)
	}
	ref, _ := decodeVars2990(t, raw)["ref"].(string)
	if ref != "hrn:node:hadronmemory.com:agent-team-system:tasks:add-role-task" {
		t.Fatalf("template ref sent = %q, want it under hadronmemory.com", ref)
	}
}

// Help (Short, Long, Example, every flag's usage) and the agent contract show no amalit.ai root.
func TestHelpAndAgenticUsageShowNoAmalitAiRoot4708(t *testing.T) {
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	check := func(where, text string) {
		for i, line := range strings.Split(text, "\n") {
			if amalitAiRoot4708.MatchString(line) {
				t.Errorf("%s line %d shows an amalit.ai root: %s", where, i+1, strings.TrimSpace(line))
			}
		}
	}
	var visit func(c *cobra.Command)
	visit = func(c *cobra.Command) {
		path := c.CommandPath()
		check(path+" Short", c.Short)
		check(path+" Long", c.Long)
		check(path+" Example", c.Example)
		for _, fs := range []*pflag.FlagSet{c.LocalFlags(), c.PersistentFlags()} {
			fs.VisitAll(func(fl *pflag.Flag) { check(path+" --"+fl.Name, fl.Usage) })
		}
		for _, sc := range c.Commands() {
			visit(sc)
		}
	}
	visit(root)
	check("agentic-usage", agentic.Doc())
}

// The CI workflows build addresses too (their defaults for the memories they read): no amalit.ai root in them either.
// Flips with the rest when the last server has moved.
func TestWorkflowDefaultsBuildNoAmalitAiRoot4708(t *testing.T) {
	files, err := filepath.Glob("../../.github/workflows/*.yml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows found: %v", err)
	}
	for _, p := range files {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if amalitAiRoot4708.MatchString(line) {
				t.Errorf("%s line %d builds an amalit.ai root: %s", filepath.Base(p), i+1, strings.TrimSpace(line))
			}
		}
	}
}
