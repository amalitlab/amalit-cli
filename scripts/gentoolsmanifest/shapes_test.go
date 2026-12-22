package gentoolsmanifest

import (
	"slices"
	"strings"
	"testing"
)

// cli#4294: each shape sits between two registrations and a commented opener,
// so a misread either loses the registration after it or lists the comment.
func TestGeneratorReadsPastShape(t *testing.T) {
	for name, shape := range map[string]string{
		// A template nested in ${} holding a comment marker.
		"nested template":             "const a = `Path${d ? ` under ${d}/*` : ''}`;",
		"nested template tags":        "const a = `<ul>${xs.map((x) => `<li>${x}</li>`).join('')}</ul>`;",
		"braces in ${}":               "const a = `${f({ k: { j: 1 } }, '}')} /* ${g(() => { return `}`; })}`;",
		"object in ${}":               "const a = `${pick({ a: 1 }, `/*`)}`;",
		"template over lines":         "const a = `one ${\n  b ? `/*` : ''\n} two`;",
		"regex after if":              "if (x) /a\\/*b/.test(y);",
		"regex after while":           "while (next()) /[/*]/.exec(s);",
		"regex after for":             "for (const s of list()) /\\/*/.test(s);",
		"regex after for await":       "for await (const s of list()) /[/*]/.exec(s);",
		"regex after for await, wide": "for  await  (const s of list()) /[/*]/.exec(s);",
		"continued string":            "const a = 'first \\\n/* second';",
		"division after !":            "const a = size! / 2; /* b / c */",
		"division after )!":           "const a = f()! / 2; const g = 'x/*';",
		"division after ++":           "const a = i++ / 2; const g = 'x/*';",
		"division after (a)":          "const a = (b + c) / 2; const g = 'x/*';",
		"division after call":         "if (x) y = f(z) / 2; const g = 'x/*';",
		"negated regex":               "const a = !/`/.test(s) && !!/\"/.test(s);",
		"quote left open on one line": "if (a) b = c\n(d) /it's/.test(e);",
	} {
		t.Run(name, func(t *testing.T) {
			root := fixture(t)
			write(t, root, "src/mcp/server.ts", "server.tool('hadron_before', 'd', {}, h);\n"+shape+"\n"+
				"server.tool('hadron_after', 'd', {}, h);\n// server.tool('hadron_commented', 'd', {}, h);\n")
			got := generate(t, root)
			if !slices.Contains(got, "hadron_before") || !slices.Contains(got, "hadron_after") {
				t.Errorf("registered tools missing: %v", got)
			}
			if slices.Contains(got, "hadron_commented") {
				t.Errorf("a commented opener is listed: %v", got)
			}
		})
	}
}

// A commented opener after a division is a comment: a / read as a regex would
// swallow the comment's opening marker.
func TestGeneratorCommentAfterDivision(t *testing.T) {
	for _, value := range []string{"size!", "(b + c)", "f()!", "list[0]!", "i++", "i--", "f(z)"} {
		t.Run(value, func(t *testing.T) {
			root := fixture(t)
			write(t, root, "src/mcp/server.ts", "const a = "+value+" / 2; /*\nserver.tool('hadron_commented', 'd', {}, h);\n*/\n")
			if got := generate(t, root); slices.Contains(got, "hadron_commented") {
				t.Errorf("a commented opener is listed: %v", got)
			}
		})
	}
}

// cli#4318: a file that ends inside a condition's ( must not leak that ( into
// the next file. Each file here ends on an open if ( and starts on a ) and a /;
// whichever one the scan reads second would take that ) as the end of the
// condition, read the / as a regex, and list the opener its comment hides. The
// two files are identical so the result does not depend on the order find
// returns them in.
func TestGeneratorOpenConditionDoesNotCrossFiles(t *testing.T) {
	root := fixture(t)
	for _, name := range []string{"first", "second"} {
		write(t, root, "src/mcp/"+name+"Tail.ts",
			") / 2; /*\nserver.tool('hadron_commented_"+name+"', 'd', {}, h);\n*/\nif (open\n")
	}
	got := generate(t, root)
	for _, n := range got {
		if strings.HasPrefix(n, "hadron_commented_") {
			t.Errorf("a commented opener is listed: %v", got)
		}
	}
}
