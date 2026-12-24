package gentoolsmanifest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cli#4266 F10: the registered name is the first argument of server.tool(. A
// quoted tool name anywhere else, such as in a description, is not one.
func TestGeneratorReadsOnlyTheFirstArgument(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", `server.tool('hadron_one_line', 'd', {}, h); // see below
  'hadron_in_a_following_line',
server.tool('hadron_with_description', "use 'hadron_in_the_same_line'", {}, h);
server.tool(TOOL_NAME, 'd', {}, h);
  'hadron_after_a_constant',
server.tool(
  TOOL_NAME, "not 'hadron_in_an_argument_line'", {}, h);
`)

	got := generate(t, root)
	for _, n := range []string{"hadron_one_line", "hadron_with_description"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
	for _, n := range []string{"hadron_in_a_following_line", "hadron_in_the_same_line", "hadron_after_a_constant", "hadron_in_an_argument_line"} {
		if slices.Contains(got, n) {
			t.Errorf("%s is quoted text, not a registration: %v", n, got)
		}
	}
}

// Every opener layout that names a tool stays readable.
func TestGeneratorOpenerLayouts(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", "server.tool('hadron_two_a', 'd', {}, h); server.tool('hadron_two_b', 'd', {}, h);\n"+
		"server.tool( // gated\n  'hadron_after_comment_opener',\n  'd', {}, h);\n"+
		"server.tool(/* name */ 'hadron_inline_comment', 'd', {}, h);\n"+
		"server.tool(\r\n\t\"hadron_crlf\",\r\n  'd', {}, h);\r\n")

	got := generate(t, root)
	for _, n := range []string{"hadron_two_a", "hadron_two_b", "hadron_after_comment_opener", "hadron_inline_comment", "hadron_crlf"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
}

// A name the disabled-tool switch lists is subtracted even when a
// server.tool( call names it too (cli#1511).
func TestDisabledNameIsSubtractedFromARegistration(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", "const off = offTeamTool(server);\nserver.tool('hadron_both', 'd', {}, h);\noff('hadron_both', 'd', {}, h);\n")
	if got := generate(t, root); slices.Contains(got, "hadron_both") {
		t.Errorf("disabled tool is listed: %v", got)
	}
}

// A block comment may hold stars and may be followed by another on the same
// line; neither hides the name nor makes the next line a registration.
func TestGeneratorBlockCommentsAroundTheName(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", "server.tool(/* x */ 'hadron_then_comment', 'd', {}, /* done */\n  'hadron_array_element', h);\n"+
		"server.tool(/** doc */ 'hadron_doc_comment', 'd', {}, h);\n"+
		"server.tool(/* a * b **/ 'hadron_starred_comment', 'd', {}, h);\n"+
		"server.tool( /* p */ /* q */\n  /** r */ 'hadron_after_two_comments', 'd', {}, h);\n")

	got := generate(t, root)
	for _, n := range []string{"hadron_then_comment", "hadron_doc_comment", "hadron_starred_comment", "hadron_after_two_comments"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
	if slices.Contains(got, "hadron_array_element") {
		t.Errorf("an argument on the next line is not a registration: %v", got)
	}
}

// A failing extractor fails the generator: the runner tools alone would pass
// for a manifest.
func TestGeneratorFailsWhenTheExtractorFails(t *testing.T) {
	real, err := exec.LookPath("awk")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	write(t, bin, "awk", "#!/bin/sh\ncase \"$1\" in *'function leading'*) echo extractor-shim-failed >&2; exit 2 ;; esac\nexec "+real+" \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "awk"), 0o755); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", filepath.Join(wd, "..", "gen-tools-manifest.sh"))
	cmd.Env = append(os.Environ(), "HADRON_SERVER_DIR="+fixture(t), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "extractor-shim-failed") {
		t.Errorf("err = %v, want the generator to fail in the extractor:\n%s", err, out)
	}
}

// cli#4291: a block comment may run over several lines between the opener and
// the name.
func TestGeneratorBlockCommentOverLines(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", `server.tool( /* starts here
  and ends here */ 'hadron_closed_on_next_line', 'd', {}, h);
server.tool( /* a

  b
  */
  'hadron_closed_later', 'd', {}, h);
server.tool(
  // why
  'hadron_after_a_comment_line', 'd', {}, h);
`)

	got := generate(t, root)
	for _, n := range []string{"hadron_closed_on_next_line", "hadron_closed_later", "hadron_after_a_comment_line"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
}

// cli#4291: server.tool( in a comment, in a string or as the tail of another
// identifier is not a registration. A comment marker inside a string is not a
// comment.
func TestGeneratorOpenerIsCode(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", `// server.tool('hadron_line_commented', 'd', {}, h);
/* server.tool('hadron_block_commented', 'd', {}, h); */
/*
server.tool('hadron_in_a_long_comment', 'd', {}, h);
*/
const a = "server.tool('hadron_in_a_string')";
const b = `+"`"+`
server.tool('hadron_in_a_template', \`+"`"+`)
`+"`"+`;
xserver.tool('hadron_other_object', 'd', {}, h);
server.tool('hadron_with_a_glob', 'matches src/**/*.ts and http://x', {}, h);
this.server.tool('hadron_member_call', 'it\'s /* not a comment', {}, h);
server.tool('hadron_after_all_that', 'd', {}, h);
`)

	got := generate(t, root)
	for _, n := range []string{"hadron_with_a_glob", "hadron_member_call", "hadron_after_all_that"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
	for _, n := range []string{"hadron_line_commented", "hadron_block_commented", "hadron_in_a_long_comment", "hadron_in_a_string", "hadron_in_a_template", "hadron_other_object"} {
		if slices.Contains(got, n) {
			t.Errorf("%s is not a registration: %v", n, got)
		}
	}
}

// A file the extractor cannot follow to its end fails the generator, naming the
// file: the tools after that point would otherwise go missing.
func TestGeneratorFailsOnAnUnclosedComment(t *testing.T) {
	for name, body := range map[string]string{"comment": "/* never closed\n", "template": "const a = `never closed\n", "interpolation": "const a = `${never(\n"} {
		root := fixture(t)
		write(t, root, "src/mcp/unclosed.ts", body+"server.tool('hadron_lost', 'd', {}, h);\n")
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", filepath.Join(wd, "..", "gen-tools-manifest.sh"))
		cmd.Env = append(os.Environ(), "HADRON_SERVER_DIR="+root)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "unclosed.ts") {
			t.Errorf("%s: err = %v, want a failure naming the file:\n%s", name, err, out)
		}
	}
}

// A regex literal may hold a quote, a backtick or a comment marker. None of
// them opens anything, and a division is not a regex.
func TestGeneratorRegexLiterals(t *testing.T) {
	root := fixture(t)
	write(t, root, "src/mcp/server.ts", "const a = /Invalid\\s+`[^`]+`/i;\n"+
		"const b = [/[/*]+/g, /don't \\/* stop/];\n"+
		"server.tool('hadron_after_regexes', 'd', {}, h);\n"+
		"if (x) return /\"/.test(y) ? 1 : total / 2; // server.tool('hadron_in_a_comment')\n"+
		"const c = width / 2 /* half */ / 3;\n"+
		"server.tool('hadron_after_divisions', 'd', {}, h);\n")

	got := generate(t, root)
	for _, n := range []string{"hadron_after_regexes", "hadron_after_divisions"} {
		if !slices.Contains(got, n) {
			t.Errorf("registered tool %s missing: %v", n, got)
		}
	}
	if slices.Contains(got, "hadron_in_a_comment") {
		t.Errorf("a commented opener is listed: %v", got)
	}
}

// The last file read is checked too: here it is the only one.
func TestGeneratorFailsWhenTheLastFileIsUnclosed(t *testing.T) {
	root := t.TempDir()
	write(t, root, "src/mcp/server.ts", "offTeamTool(server)('hadron_gone', 'd', {}, h);\n/* never closed\n")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", filepath.Join(wd, "..", "gen-tools-manifest.sh"))
	cmd.Env = append(os.Environ(), "HADRON_SERVER_DIR="+root)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "server.ts") {
		t.Errorf("err = %v, want a failure naming the file:\n%s", err, out)
	}
}
