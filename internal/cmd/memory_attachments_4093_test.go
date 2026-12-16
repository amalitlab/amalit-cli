package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#4093, cor:dmo:060:22: the memory-side attachment list and detach by
// handle. The server decides who gets the list and who may detach; the CLI shows
// what it answers.

// A handle longer than a table cell's bound: opaque, so shown and sent whole.
var handle4093 = "h_" + strings.Repeat("Ab3-", 100) + "end"

const (
	listOp4093   = "MemoryAttachments"
	detachOp4093 = "DetachMemoryFromAppByHandle"
)

func page4093(total int, items string) string {
	return `{"data":{"memory":{"id":"m1","appLinksPage":{"total":` + itoa4093(total) + `,"items":[` + items + `]}}}}`
}

func itoa4093(n int) string { b, _ := json.Marshal(n); return string(b) }

func rows4093() string {
	named := `{"linkHandle":"` + handle4093 + `","app":{"id":"app1","urn":"hrn:app:acme.com:coach","name":"Coach"},` +
		`"attachedById":"u1","attachedByHandle":"alice","createdAt":"2026-12-01T10:00:00Z","active":true}`
	hidden := `{"linkHandle":"hidden-handle","app":null,"attachedById":null,"attachedByHandle":null,` +
		`"createdAt":"2026-12-02T10:00:00Z","active":false}`
	return named + "," + hidden
}

const withheld4093 = `{"data":{"memory":{"id":"m1","appLinksPage":null}}}`

func run4093(t *testing.T, reply string, args ...string) (string, map[string]json.RawMessage, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, map[string]string{listOp4093: reply, detachOp4093: reply})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", gql.URL))
	err := root.Execute()
	return out.String(), captured, err
}

func jsonDoc4093(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
	return m
}

func TestMemoryAttachmentsText4093(t *testing.T) {
	out, captured, err := run4093(t, page4093(2, rows4093()), "memory", "attachments", "acme.com::kb")
	if err != nil {
		t.Fatal(err)
	}
	var vars map[string]any
	_ = json.Unmarshal(captured[listOp4093], &vars)
	if vars["ref"] != "hrn:mem:acme.com:kb" || vars["limit"] != float64(20) || vars["offset"] != float64(0) {
		t.Errorf("vars = %v", vars)
	}
	var namedLine, hiddenLine string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, handle4093) {
			namedLine = l
		}
		if strings.Contains(l, "hidden-handle") {
			hiddenLine = l
		}
	}
	for _, want := range []string{"hrn:app:acme.com:coach", "alice", " active"} {
		if !strings.Contains(namedLine, want) {
			t.Errorf("named row missing %q: %q", want, namedLine)
		}
	}
	for _, want := range []string{"an App in another organization", "inactive"} {
		if !strings.Contains(hiddenLine, want) {
			t.Errorf("unnamed row missing %q: %q", want, hiddenLine)
		}
	}
	if !strings.Contains(out, "total: 2") {
		t.Errorf("no total:\n%s", out)
	}
}

func TestMemoryAttachmentsJSONKeepsNullApp4093(t *testing.T) {
	out, _, err := run4093(t, page4093(2, rows4093()), "memory", "attachments", "acme.com::kb", "--json")
	if err != nil {
		t.Fatal(err)
	}
	doc := jsonDoc4093(t, out)
	if doc["withheld"] != false || doc["total"] != float64(2) || doc["memory"] != "hrn:mem:acme.com:kb" {
		t.Errorf("doc = %v", doc)
	}
	items, _ := doc["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v", doc["items"])
	}
	named, hidden := items[0].(map[string]any), items[1].(map[string]any)
	if named["handle"] != handle4093 {
		t.Errorf("handle must be whole: %v", named["handle"])
	}
	for _, k := range []string{"app", "attachedById", "attachedByHandle"} {
		v, present := hidden[k]
		if !present || v != nil {
			t.Errorf("unnamed row %s = %v (present %t), want null", k, v, present)
		}
	}
	if hidden["active"] != false {
		t.Errorf("active = %v", hidden["active"])
	}
}

func TestMemoryAttachmentsWithheldIsNotEmpty4093(t *testing.T) {
	for name, c := range map[string]struct {
		reply    string
		withheld bool
	}{"withheld": {withheld4093, true}, "empty": {page4093(0, ""), false}} {
		t.Run(name, func(t *testing.T) {
			out, _, err := run4093(t, c.reply, "memory", "attachments", "acme.com::kb", "--json")
			if err != nil {
				t.Fatal(err)
			}
			doc := jsonDoc4093(t, out)
			if doc["withheld"] != c.withheld {
				t.Errorf("withheld = %v", doc["withheld"])
			}
			if c.withheld && (doc["items"] != nil || doc["total"] != nil) {
				t.Errorf("a withheld list has no items or total: %s", out)
			}
			if !c.withheld {
				if items, ok := doc["items"].([]any); !ok || len(items) != 0 || doc["total"] != float64(0) {
					t.Errorf("an empty list is [] and 0: %s", out)
				}
			}
			text, _, err := run4093(t, c.reply, "memory", "attachments", "acme.com::kb")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(text, "not shown to you"); got != c.withheld {
				t.Errorf("text = %q", text)
			}
			if c.withheld && strings.Contains(strings.ToLower(text), "no attachments") {
				t.Errorf("a withheld list must never read as no attachments: %q", text)
			}
		})
	}
}

func TestMemoryAttachmentsPaging4093(t *testing.T) {
	out, captured, err := run4093(t, page4093(5, rows4093()), "memory", "attachments", "acme.com::kb", "--limit", "2", "--offset", "1")
	if err != nil {
		t.Fatal(err)
	}
	var vars map[string]any
	_ = json.Unmarshal(captured[listOp4093], &vars)
	if vars["limit"] != float64(2) || vars["offset"] != float64(1) {
		t.Errorf("vars = %v", vars)
	}
	for _, want := range []string{"total: 5", "--offset 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	// --limit 0 asks for the count alone and must reach the wire as 0.
	_, captured, err = run4093(t, page4093(5, ""), "memory", "attachments", "acme.com::kb", "--limit", "0", "--json")
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(captured[listOp4093], &vars)
	if vars["limit"] != float64(0) {
		t.Errorf("limit = %v", vars["limit"])
	}
	for _, bad := range [][]string{{"--limit", "-1"}, {"--offset", "-1"}} {
		_, captured, err = run4093(t, page4093(0, ""), append([]string{"memory", "attachments", "acme.com::kb"}, bad...)...)
		if err == nil || exitCodeFor(err) != exitcode.Usage || len(captured) != 0 {
			t.Errorf("%v: want a usage error and no request, got %v %v", bad, err, captured)
		}
	}
}

func TestMemoryAttachmentsUnknownMemory4093(t *testing.T) {
	_, _, err := run4093(t, `{"data":{"memory":null}}`, "memory", "attachments", "acme.com::kb")
	if err == nil || exitCodeFor(err) != exitcode.NotFound {
		t.Fatalf("want exit 4, got %v", err)
	}
}

func TestMemoryDetachByHandle4093(t *testing.T) {
	ok := `{"data":{"detachMemoryFromApp":true}}`
	out, captured, err := run4093(t, ok, "memory", "detach", "acme.com::kb", "--handle", handle4093, "--yes", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if len(captured) != 1 {
		t.Fatalf("one mutation and no read, got %v", captured)
	}
	var vars map[string]any
	_ = json.Unmarshal(captured[detachOp4093], &vars)
	if len(vars) != 2 || vars["memoryRef"] != "hrn:mem:acme.com:kb" || vars["linkHandle"] != handle4093 {
		t.Errorf("vars = %v", vars)
	}
	doc := jsonDoc4093(t, out)
	if v, present := doc["app"]; !present || v != nil || doc["handle"] != handle4093 || doc["detached"] != true {
		t.Errorf("doc = %s", out)
	}

	out, _, err = run4093(t, ok, "memory", "detach", "acme.com::kb", "--handle", handle4093, "--yes")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"✓ detached", handle4093, "hadron memory attachments hrn:mem:acme.com:kb"} {
		if !strings.Contains(out, want) {
			t.Errorf("receipt missing %q: %q", want, out)
		}
	}
	if strings.Contains(out, "another organization") {
		t.Errorf("the CLI has not read the row, so it cannot say where the App is: %q", out)
	}
}

func TestMemoryDetachByHandleConfirms4093(t *testing.T) {
	gql, captured := captureGraphQL(t, map[string]string{detachOp4093: `{"data":{"detachMemoryFromApp":true}}`})
	f, _, errOut := testFactoryTTY(t, "n\n")
	root := NewRootCmd(f)
	root.SetArgs([]string{"memory", "detach", "acme.com::kb", "--handle", handle4093, "--server", gql.URL})
	err := root.Execute()
	if err == nil || exitCodeFor(err) != exitcode.Cancelled {
		t.Fatalf("want cancelled, got %v", err)
	}
	if len(captured) != 0 {
		t.Errorf("nothing may be sent: %v", captured)
	}
	for _, want := range []string{"every attachment of hrn:mem:acme.com:kb to that App", handle4093} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("prompt missing %q: %q", want, errOut.String())
		}
	}
}

func TestMemoryDetachAppXorHandle4093(t *testing.T) {
	for name, extra := range map[string][]string{
		"both":         {"--app", "acme.com:coach", "--handle", "h"},
		"neither":      {},
		"empty handle": {"--handle", ""},
		"empty app":    {"--app", "", "--handle", "h"},
	} {
		t.Run(name, func(t *testing.T) {
			_, captured, err := run4093(t, `{"data":{"detachMemoryFromApp":true}}`,
				append([]string{"memory", "detach", "acme.com::kb", "--yes"}, extra...)...)
			if err == nil || exitCodeFor(err) != exitcode.Usage {
				t.Fatalf("want exit 2, got %v", err)
			}
			if !strings.Contains(err.Error(), "--handle") {
				t.Errorf("the refusal names both flags: %v", err)
			}
			if len(captured) != 0 {
				t.Errorf("nothing may be sent: %v", captured)
			}
		})
	}
}

func TestMemoryDetachByHandleRefusals4093(t *testing.T) {
	for code, want := range map[string]int{"FORBIDDEN": exitcode.Forbidden, "MEMORY_NOT_FOUND": exitcode.NotFound} {
		_, _, err := run4093(t, `{"data":null,"errors":[{"message":"no","path":["detachMemoryFromApp"],"extensions":{"code":"`+code+`"}}]}`,
			"memory", "detach", "acme.com::kb", "--handle", "h", "--yes")
		if err == nil || exitCodeFor(err) != want {
			t.Errorf("%s: %v, want exit %d", code, err, want)
		}
	}
}

// Both calls are the signed-in person's: the server refuses a worker session, so a
// bound worktree's session is not attached.
func TestMemoryAttachmentsSendNoWorkerSession4093(t *testing.T) {
	for op, args := range map[string][]string{
		listOp4093:   {"memory", "attachments", "acme.com::kb"},
		detachOp4093: {"memory", "detach", "acme.com::kb", "--handle", "h", "--yes"},
	} {
		writeTeamBinding(t)
		srv, calls := attnServer(t, map[string]string{
			listOp4093:   page4093(0, ""),
			detachOp4093: `{"data":{"detachMemoryFromApp":true}}`,
		})
		setTeamBindingServer(t, srv.URL)
		f, _ := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs(append([]string{"--server", srv.URL}, args...))
		if err := root.Execute(); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if len(*calls) != 1 || (*calls)[0].Op != op || (*calls)[0].Session != "" {
			t.Errorf("%s calls = %+v", op, *calls)
		}
	}
}

// Shipped text says attachment, never "link" (D-2026-11-26-001), and the help
// states what a handle detach removes.
func TestMemoryAttachmentsWording4093(t *testing.T) {
	help := func(args ...string) string {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetOut(f.IOStreams.Out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(out.String()), " ")
	}
	list := help("memory", "attachments", "--help")
	if m := retiredTerm3277.FindString(list); m != "" {
		t.Errorf("attachments help says %q:\n%s", m, list)
	}
	for _, want := range []string{"not shown to them", "an App in another organization", "inactive", "uninstalled or deleted"} {
		if !strings.Contains(list, want) {
			t.Errorf("attachments help missing %q", want)
		}
	}
	if h := help("memory", "detach", "--help"); !strings.Contains(h, "removes every attachment of the memory to that App") {
		t.Errorf("detach help must say what a handle removes:\n%s", h)
	}
}
