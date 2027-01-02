package team

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4827: both operations select Session.familyNote, so every caller of either must go through withFamilyNoteFallback, or
// an older server refuses that caller's whole document at validation (the blind review's F1: `session log --pr` moves the
// PR pointer through the same UpdateTeamSession).
func TestEveryCallerOfTheFamilyNoteOperationsIsWrapped4827(t *testing.T) {
	call := regexp.MustCompile(`gen\.(StartTeamSession|UpdateTeamSession)\(ctx, ([^,]*)`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range call.FindAllStringSubmatch(string(b), -1) {
			seen++
			if !strings.HasPrefix(m[2], "withFamilyNoteFallback(") {
				t.Errorf("%s: gen.%s is called with %q, not through withFamilyNoteFallback", f, m[1], m[2])
			}
		}
	}
	if seen < 3 {
		t.Errorf("the scan found %d callers, want at least the three it guards", seen)
	}
}

// The fallback strips the field by matching its line in the generated document. A regeneration that changes the layout would
// silently turn the fallback off, so the stripped document is pinned from the generated text itself (blind F3).
func TestTheFamilyNoteLineIsFoundInTheGeneratedDocuments4827(t *testing.T) {
	for name, doc := range map[string]string{"StartTeamSession": gen.StartTeamSession_Operation, "UpdateTeamSession": gen.UpdateTeamSession_Operation} {
		if !strings.Contains(doc, "familyNote") {
			t.Fatalf("%s no longer selects familyNote", name)
		}
		stripped := familyNoteLine.ReplaceAllString(doc, "")
		if strings.Contains(stripped, "familyNote") || stripped == doc {
			t.Errorf("%s: the fallback cannot strip familyNote from the generated document", name)
		}
		if len(doc)-len(stripped) > 40 {
			t.Errorf("%s: the strip removed more than the field's line (%d bytes)", name, len(doc)-len(stripped))
		}
	}
}

func TestPrintFamilyNoteBounds4827(t *testing.T) {
	var b strings.Builder
	long := strings.Repeat("x", 2000)
	printFamilyNote(&b, false, &long)
	if got := strings.TrimSuffix(strings.TrimPrefix(b.String(), "warning: "), "\n"); len([]rune(got)) != familyNoteMaxRunes {
		t.Errorf("a long note is cut at %d runes, got %d", familyNoteMaxRunes, len([]rune(got)))
	}
	empty, none := "", (*string)(nil)
	for name, note := range map[string]*string{"empty": &empty, "nil": none} {
		b.Reset()
		printFamilyNote(&b, false, note)
		if b.Len() != 0 {
			t.Errorf("%s note prints nothing, got %q", name, b.String())
		}
	}
	b.Reset()
	printFamilyNote(&b, true, &long)
	if b.Len() != 0 {
		t.Errorf("--json prints nothing extra: %q", b.String())
	}
}

// scriptedClient answers each request with the next canned error (nil = success) and records the queries it saw.
type scriptedClient4827 struct {
	answers []error
	queries []string
}

func (c *scriptedClient4827) MakeRequest(_ context.Context, req *graphql.Request, _ *graphql.Response) error {
	c.queries = append(c.queries, req.Query)
	var err error
	if len(c.answers) > 0 {
		err, c.answers = c.answers[0], c.answers[1:]
	}
	return err
}

func validation4827(fields ...string) error {
	var errs gqlerror.List
	for _, f := range fields {
		errs = append(errs, &gqlerror.Error{Message: `Cannot query field "` + f + `" on type "Session".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}})
	}
	return errs
}

// A server older than BOTH the credential fields and familyNote: the note goes first, then the credential fields, and the bind
// goes through (blind/local F4). Another operation is never rewritten, even if its document names the field (local F3).
func TestStackedFallbacksOnAServerOlderThanBoth4827(t *testing.T) {
	f := &cmdutil.Factory{IOStreams: &output.IOStreams{ErrOut: io.Discard}}
	doc := gen.StartTeamSession_Operation
	inner := &scriptedClient4827{answers: []error{
		validation4827("familyNote", "credential", "credentialAccepted"), // the whole document, refused
		validation4827("credential", "credentialAccepted"),               // without the note, still refused
		nil, // without both
	}}
	c := withFamilyNoteFallback(withCredentialFieldFallback(f, inner))
	if err := c.MakeRequest(context.Background(), &graphql.Request{OpName: "StartTeamSession", Query: doc}, &graphql.Response{}); err != nil {
		t.Fatalf("the bind must go through: %v", err)
	}
	last := inner.queries[len(inner.queries)-1]
	if strings.Contains(last, "familyNote") || strings.Contains(last, "credential") || len(inner.queries) < 3 {
		t.Errorf("the last request still selects a refused field (%d requests):\n%s", len(inner.queries), last)
	}
	other := &scriptedClient4827{answers: []error{validation4827("familyNote")}}
	err := withFamilyNoteFallback(other).MakeRequest(context.Background(), &graphql.Request{OpName: "SomethingElse", Query: doc}, &graphql.Response{})
	if err == nil || len(other.queries) != 1 {
		t.Errorf("another operation is not rewritten: err=%v requests=%d", err, len(other.queries))
	}
}
