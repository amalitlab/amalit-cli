// Command schemadrift decides whether a regenerated genqlient client differs from the
// committed one in a way that can break the CLI (hadron-cli#4737).
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io"
	"os"
	"sort"
	"strings"
)

// Result is what Compare found.
type Result struct {
	Fires   []string // changes that can break an operation the CLI uses
	Ignored []string // changes that cannot: doc comments, an optional input field the CLI does not send
	// MutationFields names each ignored new field of an input a mutation takes (#4737, Xabat's ruling on F4): a
	// refresh would send it as null, which the server reads as "clear", unless a query adds omitempty for it.
	MutationFields []string
	Operations     []string // the operations compared
}

// Compare reads two generated clients and sorts every difference into one that can break an
// operation the CLI uses (Fires) and one that cannot (Ignored).
//
// It ignores exactly two kinds of change, and fires on everything else:
//   - comment text: the doc comments genqlient copies from the server's descriptions;
//   - a field ADDED to an input struct and optional (nullable, or tagged omitempty), with the getter,
//     and the types only it reaches, that come with it: a server that grows an optional argument
//     the CLI never sends cannot break a request the CLI makes.
//
// Everything else is a break or may be one: a renamed or removed field, a changed type, an
// optional field made required, a new required field, a changed or removed operation, a changed
// enum. Unknown differences fire; the check errs toward the heads-up it always was.
func Compare(oldSrc, newSrc []byte) (Result, error) {
	o, err := load(oldSrc)
	if err != nil {
		return Result{}, fmt.Errorf("committed client: %w", err)
	}
	n, err := load(newSrc)
	if err != nil {
		return Result{}, fmt.Errorf("regenerated client: %w", err)
	}
	var r Result
	r.Operations = o.operations
	mutIn := n.mutationInputs()
	for t := range o.mutationInputs() {
		mutIn[t] = true
	}
	for _, k := range sortedKeys(o.decls) {
		if _, ok := n.decls[k]; !ok {
			r.Fires = append(r.Fires, "removed: "+k)
		}
	}
	added := map[string]*decl{}
	extras := map[string][]field{} // type name -> the optional fields it gained
	commentOnly := 0
	for _, k := range sortedKeys(n.decls) {
		od, ok := o.decls[k]
		nd := n.decls[k]
		switch {
		case !ok:
			added[k] = nd
		case od.text == nd.text:
			if od.raw != nd.raw {
				commentOnly++
			}
		case od.fields != nil && nd.fields != nil:
			extra, ok := optionalAdditions(od, nd)
			if !ok {
				r.Fires = append(r.Fires, "changed: "+k)
				continue
			}
			extras[nd.name] = extra
			for _, f := range extra {
				note := hazard(f, nd.name)
				if mutIn[nd.name] {
					r.MutationFields = append(r.MutationFields, nd.name+"."+f.name+hazard(f, nd.name))
					continue
				}
				r.Ignored = append(r.Ignored, "new optional input field the CLI does not send: "+nd.name+"."+f.name+note)
			}
		default:
			r.Fires = append(r.Fires, "changed: "+k)
		}
	}
	if commentOnly > 0 {
		r.Ignored = append(r.Ignored, fmt.Sprintf("comment text changed in %d declarations", commentOnly))
	}
	// What only an ignored field brings with it: its getter, a new type it names (and that type's
	// fields' types, methods, constants and list).
	for typ, fs := range extras {
		for _, f := range fs {
			if d, ok := added["func ("+typ+") Get"+f.name]; ok {
				d.owned = true
			}
			for _, id := range f.idents {
				markOwned(added, id)
			}
		}
	}
	for _, d := range added {
		if t, ok := added["type "+d.name]; ok && t.owned && d.name != "" {
			d.owned = true
		}
	}
	for _, k := range sortedKeys(added) {
		if added[k].owned {
			r.Ignored = append(r.Ignored, "added only for an optional input field: "+k)
		} else {
			r.Fires = append(r.Fires, "added: "+k)
		}
	}
	return r, nil
}

// graphqlName is the field's name on the wire (its json tag), which is what @genqlient(for: ...) takes.
func graphqlName(f field) string {
	if i := strings.Index(f.text, `json:"`); i >= 0 {
		rest := f.text[i+len(`json:"`):]
		if j := strings.IndexAny(rest, `,"`); j > 0 {
			return rest[:j]
		}
	}
	return f.name
}

func hazard(f field, typ string) string {
	if f.omit {
		return " (omitempty: left off the request when unset)"
	}
	return " (no omitempty: once the snapshot is refreshed the client sends it as null unless a query adds @genqlient(for: \"" + typ + "." + graphqlName(f) + "\", omitempty: true))"
}

// mutationInputs is the set of struct types a mutation's variables reach: the inputs a mutation takes.
func (c *client) mutationInputs() map[string]bool {
	out := map[string]bool{}
	var walk func(string)
	walk = func(t string) {
		if out[t] {
			return
		}
		d, ok := c.decls["type "+t]
		if !ok || d.fields == nil {
			return
		}
		out[t] = true
		for _, f := range d.fields {
			for _, id := range f.idents {
				walk(id)
			}
		}
	}
	for _, op := range c.operations {
		doc := c.decls["const "+op+"_Operation"]
		if doc == nil || !strings.HasPrefix(strings.TrimSpace(strings.Trim(doc.val, "`\"")), "mutation") {
			continue
		}
		if v, ok := c.decls["type __"+op+"Input"]; ok {
			for _, f := range v.fields {
				for _, id := range f.idents {
					walk(id)
				}
			}
		}
	}
	return out
}

type field struct {
	name   string
	text   string
	idents []string // type names the field's type mentions
	opt    bool     // nullable (a pointer) or tagged omitempty: the server does not require it
	omit   bool     // json tag has omitempty: unset, it is left off the request rather than sent as null
}

type decl struct {
	key    string
	name   string // the type name, the receiver's type name, or the value's declared type
	text   string // printed without comments: what is compared
	raw    string // printed with comments: only to say that a comment moved
	fields []field
	isType bool
	val    string // the value of a string constant: an operation document
	owned  bool   // set for an added decl that only an ignored optional field reaches
}

type client struct {
	decls      map[string]*decl
	operations []string
}

func load(src []byte) (*client, error) {
	fset := token.NewFileSet()
	plain, err := parser.ParseFile(fset, "", src, 0)
	if err != nil {
		return nil, err
	}
	withComments, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	c := &client{decls: map[string]*decl{}}
	rawOf := map[string]string{}
	for _, d := range withComments.Decls {
		for _, e := range split(d) {
			rawOf[e.key] = strings.Join(strings.Fields(e.print(token.NewFileSet())), " ")
		}
	}
	for _, d := range plain.Decls {
		for _, e := range split(d) {
			e.text = strings.Join(strings.Fields(e.print(fset)), " ")
			e.raw = rawOf[e.key]
			if _, dup := c.decls[e.key]; dup {
				return nil, fmt.Errorf("two declarations of %s", e.key)
			}
			c.decls[e.key] = e.decl
			if strings.HasPrefix(e.key, "const ") && strings.HasSuffix(e.key, "_Operation") {
				c.operations = append(c.operations, strings.TrimSuffix(strings.TrimPrefix(e.key, "const "), "_Operation"))
			}
		}
	}
	sort.Strings(c.operations)
	return c, nil
}

// entry is one declaration, with the node to print.
type entry struct {
	*decl
	node any
}

func (e *entry) print(fset *token.FileSet) string {
	var b bytes.Buffer
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
	if err := cfg.Fprint(&b, fset, e.node); err != nil {
		return ""
	}
	return b.String()
}

// split breaks a declaration into the units that are compared one by one: a type, a const or var
// spec, a function.
func split(d ast.Decl) []*entry {
	var out []*entry
	switch d := d.(type) {
	case *ast.FuncDecl:
		recv := ""
		if d.Recv != nil && len(d.Recv.List) == 1 {
			recv = typeName(d.Recv.List[0].Type)
		}
		out = append(out, &entry{decl: &decl{key: "func (" + recv + ") " + d.Name.Name, name: recv}, node: d})
	case *ast.GenDecl:
		for _, sp := range d.Specs {
			var whole any = sp
			if len(d.Specs) == 1 {
				whole = d // the doc comment hangs on the declaration, not the spec
			}
			switch sp := sp.(type) {
			case *ast.TypeSpec:
				e := &entry{decl: &decl{key: "type " + sp.Name.Name, name: sp.Name.Name, isType: true}, node: whole}
				if st, ok := sp.Type.(*ast.StructType); ok {
					e.fields = []field{}
					for _, f := range st.Fields.List {
						_, ptr := f.Type.(*ast.StarExpr)
						omit := f.Tag != nil && strings.Contains(f.Tag.Value, ",omitempty")
						// Optional means nullable: genqlient (optional: pointer) writes a nullable input field as a
						// pointer and a required one as a plain value. omitempty is added by hand, per field, in the
						// query files, so a new field arrives without it (#4737, QA on the first head).
						opt := omit || ptr
						var ids []string
						ast.Inspect(f.Type, func(x ast.Node) bool {
							if id, ok := x.(*ast.Ident); ok {
								ids = append(ids, id.Name)
							}
							return true
						})
						text := exprText(f)
						for _, nm := range f.Names {
							e.fields = append(e.fields, field{name: nm.Name, text: text, idents: ids, opt: opt, omit: omit})
						}
					}
				}
				out = append(out, e)
			case *ast.ValueSpec:
				names := make([]string, 0, len(sp.Names))
				for _, nm := range sp.Names {
					names = append(names, nm.Name)
				}
				owner := ""
				if sp.Type != nil {
					owner = typeName(sp.Type)
				}
				if owner == "" && len(names) == 1 && strings.HasPrefix(names[0], "All") {
					owner = strings.TrimPrefix(names[0], "All")
				}
				kind := d.Tok.String()
				val := ""
				if len(sp.Values) == 1 {
					if bl, ok := sp.Values[0].(*ast.BasicLit); ok && bl.Kind == token.STRING {
						val = bl.Value
					}
				}
				out = append(out, &entry{decl: &decl{key: kind + " " + strings.Join(names, ", "), name: owner, val: val}, node: whole})
			}
		}
	}
	return out
}

func exprText(f *ast.Field) string {
	var b bytes.Buffer
	_ = printer.Fprint(&b, token.NewFileSet(), f.Type)
	tag := ""
	if f.Tag != nil {
		tag = f.Tag.Value
	}
	return b.String() + " " + tag
}

func typeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return typeName(e.X)
	}
	return ""
}

// optionalAdditions reports the fields nd has beyond od, and whether the difference is only that:
// every od field is present and unchanged, every extra one optional.
func optionalAdditions(od, nd *decl) ([]field, bool) {
	oldBy := map[string]field{}
	for _, f := range od.fields {
		oldBy[f.name] = f
	}
	var extra []field
	seen := 0
	for _, f := range nd.fields {
		if of, ok := oldBy[f.name]; ok {
			if of.text != f.text {
				return nil, false
			}
			seen++
			continue
		}
		if !f.opt {
			return nil, false
		}
		extra = append(extra, f)
	}
	if seen != len(od.fields) || len(extra) == 0 {
		return nil, false
	}
	return extra, true
}

// markOwned marks the added type id, and the types its fields name, as brought by an ignored field.
func markOwned(added map[string]*decl, id string) {
	d, ok := added["type "+id]
	if !ok || d.owned {
		return
	}
	d.owned = true
	for _, f := range d.fields {
		for _, sub := range f.idents {
			markOwned(added, sub)
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: schemadrift <committed generated.go> <regenerated generated.go>")
		os.Exit(2)
	}
	a, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	b, err := os.ReadFile(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	r, err := Compare(a, b)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	report(os.Stdout, r)
	if len(r.Fires) > 0 {
		os.Exit(1)
	}
}

// report says what was compared and what was found, so a run's log shows which operations the
// verdict covers (a green run that compared nothing would read the same as one that compared all).
func report(w io.Writer, r Result) {
	fmt.Fprintf(w, "compared %d operations the CLI uses:\n", len(r.Operations))
	line := " "
	for _, op := range r.Operations {
		if len(line)+len(op)+1 > 110 {
			fmt.Fprintln(w, line)
			line = " "
		}
		line += " " + op
	}
	if line != " " {
		fmt.Fprintln(w, line)
	}
	for _, m := range r.Ignored {
		fmt.Fprintln(w, "ignored (cannot break the CLI):", m)
	}
	if len(r.MutationFields) > 0 {
		fmt.Fprintln(w, "new fields on an input a mutation takes (ignored, but a refresh sends each as null, which the server reads as clear, unless a query sets omitempty for it):")
		for _, m := range r.MutationFields {
			fmt.Fprintln(w, "  mutation-input field:", m)
		}
	}
	for _, m := range r.Fires {
		fmt.Fprintln(w, "DRIFT:", m)
	}
}
