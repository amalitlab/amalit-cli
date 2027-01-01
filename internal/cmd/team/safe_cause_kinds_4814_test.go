package team

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
	"testing"
)

// cli#4814: the record-cause display (safeCause) and the list in delivery.Event.Cause's doc are kept by hand, so they are pinned to
// the Kind constants the reader really has. The direction that matters is that nothing is shown by default: a kind is shown only once
// it is named in safeCause, and a new kind fails here until someone either names it there or lists it in withheldKinds on purpose.
var withheldKinds = map[string]bool{} // kinds that exist and are deliberately NOT shown in the display; none today

// kindConstants reads the Kind constants (name and value) from bindingcache.go, as TestEveryKindIsWordedOrNamedNotOpenPath4801 does.
func kindConstants(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../../bindingcache/bindingcache.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, sp := range gd.Specs {
			vs := sp.(*ast.ValueSpec)
			if id, ok := vs.Type.(*ast.Ident); ok && id.Name == "Kind" {
				for i := range vs.Names {
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok {
						kinds = append(kinds, strings.Trim(lit.Value, `"`))
					}
				}
			}
		}
	}
	if len(kinds) < 7 {
		t.Fatalf("read only %d Kind constants: %v", len(kinds), kinds)
	}
	return kinds
}

func TestSafeCauseNamesExactlyTheKindsItShows4814(t *testing.T) {
	kinds := kindConstants(t)
	isKind := map[string]bool{"untrusted": true} // Untrusted.Code()'s answer for an error with no kind
	for _, k := range kinds {
		isKind[k] = true
		shown := safeCause.MatchString("w record " + k)
		if !shown && !withheldKinds[k] {
			t.Errorf("kind %q is neither shown by safeCause nor listed in withheldKinds: name it in the display, or withhold it on purpose", k)
		}
		if shown && withheldKinds[k] {
			t.Errorf("kind %q is listed as withheld and safeCause shows it", k)
		}
	}
	// And the other way: every word the display accepts is a kind (or the no-kind fallback), so a retired or misspelt word is not shown.
	alt := regexp.MustCompile(`record \(([^)]*)\)\$`).FindStringSubmatch(safeCause.String())
	if alt == nil {
		t.Fatalf("cannot read the alternatives of safeCause: %s", safeCause)
	}
	for _, w := range strings.Split(alt[1], "|") {
		if !isKind[w] {
			t.Errorf("safeCause shows %q, which is no Kind constant", w)
		}
	}
	for _, unknown := range []string{"w record some_new_kind", "w record Link", "w record link2", "w record "} {
		if safeCause.MatchString(unknown) {
			t.Errorf("safeCause shows %q: an unknown word must be withheld", unknown)
		}
	}
}

func TestEventCauseDocListsEveryShownKind4814(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "../../delivery/deliver.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var doc string
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "Event" {
			return true
		}
		for _, fld := range ts.Type.(*ast.StructType).Fields.List {
			for _, nm := range fld.Names {
				if nm.Name == "Cause" && fld.Doc != nil {
					doc = fld.Doc.Text()
				}
			}
		}
		return false
	})
	if doc == "" {
		t.Fatal("cannot find the doc of delivery.Event.Cause")
	}
	for _, k := range kindConstants(t) {
		if !withheldKinds[k] && !strings.Contains(doc, k) {
			t.Errorf("the doc of Event.Cause does not list kind %q", k)
		}
	}
}
