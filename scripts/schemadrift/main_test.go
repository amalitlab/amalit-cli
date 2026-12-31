package main

import (
	"strings"
	"testing"
)

// base is a miniature of what genqlient writes: an operation, its response, an input type with a
// required and an optional field, an enum, and the getters.
const base = `package gen

const GetThing_Operation = ` + "`query GetThing($id: ID!) { thing(id: $id) { id name } }`" + `

// A thing.
type Thing struct {
	// The id.
	Id string ` + "`json:\"id\"`" + `
	Name string ` + "`json:\"name\"`" + `
}

// GetId returns Thing.Id, and is useful for accessing the field via an interface.
func (v *Thing) GetId() string { return v.Id }

// GetName returns Thing.Name, and is useful for accessing the field via an interface.
func (v *Thing) GetName() string { return v.Name }

type ThingInput struct {
	Label string  ` + "`json:\"label\"`" + `
	Note  *string ` + "`json:\"note,omitempty\"`" + `
}

// GetLabel returns ThingInput.Label, and is useful for accessing the field via an interface.
func (v *ThingInput) GetLabel() string { return v.Label }

// GetNote returns ThingInput.Note, and is useful for accessing the field via an interface.
func (v *ThingInput) GetNote() *string { return v.Note }

type Color string

const (
	ColorRed Color = "RED"
)

var AllColor = []Color{
	ColorRed,
}
`

func swap(s, from, to string) string {
	if !strings.Contains(s, from) {
		panic("fixture does not contain " + from)
	}
	return strings.Replace(s, from, to, 1)
}

func TestCompare(t *testing.T) {
	cases := []struct {
		name string
		new  string
		fire bool
	}{
		{"identical", base, false},
		{"a doc comment reworded", swap(base, "// A thing.", "// A thing, as the server now says it."), false},
		{"a doc comment added on a field", swap(base, "\tName string", "\t// The display name.\n\tName string"), false},
		{"a doc comment removed", swap(base, "// The id.\n", ""), false},
		{"a new optional input field the CLI does not send",
			swap(swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  *string `json:\"note,omitempty\"`\n\t// Extra.\n\tExtra *int `json:\"extra,omitempty\"`"),
				"type Color string", "// GetExtra returns ThingInput.Extra, and is useful for accessing the field via an interface.\nfunc (v *ThingInput) GetExtra() *int { return v.Extra }\n\ntype Color string"), false},
		{"a new optional input field of a new input type",
			swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  *string `json:\"note,omitempty\"`\n\tNest *NestInput `json:\"nest,omitempty\"`") +
				"\ntype NestInput struct {\n\tA string `json:\"a\"`\n}\n\nfunc (v *NestInput) GetA() string { return v.A }\n", false},
		{"a renamed response field", swap(base, "\tName string `json:\"name\"`", "\tTitle string `json:\"title\"`"), true},
		{"a removed response field", swap(base, "\tName string `json:\"name\"`\n", ""), true},
		{"a removed input field", swap(base, "\tNote  *string `json:\"note,omitempty\"`\n", ""), true},
		{"a changed type", swap(base, "\tId string `json:\"id\"`", "\tId int `json:\"id\"`"), true},
		{"an optional field made required", swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  string `json:\"note\"`"), true},
		// What genqlient writes for a field new on the server: a pointer with no omitempty (omitempty is added by hand, per field, in the query files).
		{"a new nullable input field with no omitempty", swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  *string `json:\"note,omitempty\"`\n\tLost *bool `json:\"lost\"`"), false},
		{"a new nullable list with no omitempty is not told from a required one", swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  *string `json:\"note,omitempty\"`\n\tMany []string `json:\"many\"`"), true},
		{"an optional input field renamed to another optional one", swap(swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tOther *string `json:\"other,omitempty\"`"), "GetNote returns ThingInput.Note", "GetOther returns ThingInput.Other"), true},
		{"a declaration nothing optional brings", base + "\nfunc Unrelated() int { return 1 }\n", true},
		{"a new type nothing optional names", base + "\ntype Stray struct {\n\tA string `json:\"a\"`\n}\n", true},
		{"a new required input field", swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  *string `json:\"note,omitempty\"`\n\tMust string `json:\"must\"`"), true},
		{"an operation removed", swap(base, "const GetThing_Operation = `query GetThing($id: ID!) { thing(id: $id) { id name } }`", ""), true},
		{"an operation document changed", swap(base, "{ id name } }", "{ id } }"), true},
		{"an enum value removed", swap(swap(base, "\tColorRed Color = \"RED\"\n", ""), "\tColorRed,\n", ""), true},
		{"an optional field changes type", swap(base, "Note  *string", "Note  *int"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := Compare([]byte(base), []byte(c.new))
			if err != nil {
				t.Fatal(err)
			}
			if got := len(r.Fires) > 0; got != c.fire {
				t.Fatalf("fires=%v want %v; fires=%q ignored=%q", got, c.fire, r.Fires, r.Ignored)
			}
		})
	}
}

func TestCompareNamesTheOperationsItCompared(t *testing.T) {
	r, err := Compare([]byte(base), []byte(base))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Operations) != 1 || r.Operations[0] != "GetThing" {
		t.Fatalf("operations = %q, want [GetThing]", r.Operations)
	}
}

func TestAFieldWithNoOmitemptyIsReportedWithItsHazard(t *testing.T) {
	r, err := Compare([]byte(base), []byte(swap(base, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  *string `json:\"note,omitempty\"`\n\tLost *bool `json:\"lost\"`")))
	if err != nil || len(r.Fires) != 0 {
		t.Fatalf("err=%v fires=%q", err, r.Fires)
	}
	if !strings.Contains(strings.Join(r.Ignored, "\n"), "ThingInput.Lost (no omitempty") {
		t.Fatalf("the ignored field must say that a refresh will send it as null: %q", r.Ignored)
	}
}

func TestIgnoredChangesAreReported(t *testing.T) {
	r, err := Compare([]byte(base), []byte(swap(base, "// A thing.", "// Another.")))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Fires) != 0 {
		t.Fatalf("fires = %q", r.Fires)
	}
	if len(r.Ignored) == 0 {
		t.Fatal("an ignored change must still be named, so the run says what it let through")
	}
}

func TestUnparsableInputIsAnError(t *testing.T) {
	if _, err := Compare([]byte(base), []byte("not go")); err == nil {
		t.Fatal("want an error for a client that does not parse, not a verdict")
	}
}

// Xabat's ruling on #4739 F4: a new nullable field on an input a MUTATION takes is still not drift, but the
// log names it under its own heading, since a refresh would send it as null (clear) without omitempty.
func TestANewFieldOnAMutationInputIsNamedUnderItsOwnHeading(t *testing.T) {
	withMutation := base + "\nconst Make_Operation = `mutation Make($input: ThingInput!) { make(input: $input) { id } }`\n\ntype __MakeInput struct {\n\tInput ThingInput `json:\"input\"`\n}\n"
	withQuery := base + "\nconst Look_Operation = `query Look($input: ThingInput!) { look(input: $input) { id } }`\n\ntype __LookInput struct {\n\tInput ThingInput `json:\"input\"`\n}\n"
	grown := func(src string) string {
		return swap(src, "\tNote  *string `json:\"note,omitempty\"`", "\tNote  *string `json:\"note,omitempty\"`\n\tLost *bool `json:\"lost\"`")
	}
	r, err := Compare([]byte(withMutation), []byte(grown(withMutation)))
	if err != nil || len(r.Fires) != 0 {
		t.Fatalf("err=%v fires=%q", err, r.Fires)
	}
	if len(r.MutationFields) != 1 || !strings.HasPrefix(r.MutationFields[0], "ThingInput.Lost (no omitempty") || !strings.Contains(r.MutationFields[0], `for: "ThingInput.lost"`) {
		t.Fatalf("mutation fields = %q", r.MutationFields)
	}
	var b strings.Builder
	report(&b, r)
	if !strings.Contains(b.String(), "mutation-input field: ThingInput.Lost") || !strings.Contains(b.String(), "reads as clear") {
		t.Fatalf("the report does not name the field under its heading:\n%s", b.String())
	}
	q, err := Compare([]byte(withQuery), []byte(grown(withQuery)))
	if err != nil || len(q.Fires) != 0 || len(q.MutationFields) != 0 {
		t.Fatalf("a query input is not a mutation input: err=%v fires=%q mutation=%q", err, q.Fires, q.MutationFields)
	}
}
